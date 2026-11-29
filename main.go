package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

const (
	maxBytes       = 5 * 1024 * 1024
	cryptoFileName = "crypto_history.csv"
	intervalDays   = 1
)

var httpClient = &http.Client{
	Timeout: 15 * time.Second,
}

func doRequest(url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	var resp *http.Response
	for i := 0; i < 3; i++ {
		resp, err = httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			resp.Body.Close()
			fmt.Printf("⚠️ 触发限流 (429)，等待 5 秒后重试 (%d/3)...\n", i+1)
			time.Sleep(5 * time.Second)
			continue
		}
		return resp, nil
	}
	return resp, nil
}

type CoinData struct {
	ID                string   `json:"id"`
	Symbol            string   `json:"symbol"`
	CurrentPrice      float64  `json:"current_price"`
	TotalVolume       float64  `json:"total_volume"`
	MarketCap         float64  `json:"market_cap"`
	Change1d          *float64 `json:"price_change_percentage_24h"`
	MarketCapChange1d *float64 `json:"market_cap_change_percentage_24h"`
}

func main() {
	loc := time.FixedZone("UTC+8", 8*3600)
	p := message.NewPrinter(language.English)
	caser := cases.Title(language.English)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	isCI := os.Getenv("GITHUB_ACTIONS") == "true"

	fmt.Println("================================================================================")
	fmt.Println(" 🌍 全球加密资产全景监控程序 (v9.1 智能环境版)")
	fmt.Printf(" 💾 数据保存至: %s\n", cryptoFileName)
	if isCI {
		fmt.Println(" 🤖 运行模式: GitHub Actions (单次执行后自动退出)")
	} else {
		fmt.Println(" 💻 运行模式: 本地/服务器 (长期驻留运行)")
	}
	fmt.Println("================================================================================\n")

	headers := []string{
		"采集时间 (UTC+8)", "类别", "代码/ID", "名称/符号",
		"价格 (USD)", "1天价格涨幅 (%)", "市值 (USD)", "1天市值涨幅 (%)", "24h体量 (USD)", "1天体量涨幅 (%)",
	}

	repairAndEnsureCSV(cryptoFileName, headers)

	for {
		fmt.Printf("\n[%s] 🚀 正在发起网络请求，请稍候...\n", time.Now().In(loc).Format("2006-01-02 15:04:05"))

		successCrypto := fetchAndSaveCryptoData(p, caser, loc)

		if isCI {
			if successCrypto {
				fmt.Println("✅ [CI] 单次任务成功完成，准备退出。")
			} else {
				fmt.Println("⚠️ [CI] 单次任务失败，准备退出。")
			}
			return
		}

		now := time.Now().In(loc)
		nextRun := now.Add(time.Duration(intervalDays) * 24 * time.Hour)
		duration := nextRun.Sub(now)

		if duration <= 0 {
			duration = 24 * time.Hour
		}

		fmt.Println("--------------------------------------------------------------------------------")
		if successCrypto {
			fmt.Printf("✅ 任务成功完成。程序将休眠，等待下次执行。\n")
		} else {
			fmt.Printf("⚠️ 任务失败。程序仍将休眠，等待下个周期重试。\n")
		}
		fmt.Printf("⏱️  下次执行时间: %s (距今约 %d 天)\n", nextRun.Format("2006-01-02 15:04:05"), intervalDays)
		fmt.Println("--------------------------------------------------------------------------------")
		fmt.Println("💡 提示: 按 Ctrl+C 可安全停止程序。")

		select {
		case <-sigChan:
			fmt.Println("\n🛑 收到退出信号，程序正在安全关闭...")
			return
		case <-time.After(duration):
			continue
		}
	}
}

func repairAndEnsureCSV(fileName string, headers []string) {
	if _, err := os.Stat(fileName); err == nil {
		file, err := os.Open(fileName)
		if err == nil {
			reader := csv.NewReader(file)
			firstRow, err := reader.Read()
			file.Close()

			if err == nil && len(firstRow) == len(headers) {
				match := true
				for i, h := range headers {
					if firstRow[i] != h {
						match = false
						break
					}
				}
				if match {
					fmt.Printf("✅ 检测到正常且表头匹配的文件: %s，将继续安全追加数据。\n", fileName)
					return
				}
			}
		}

		backupName := fileName + ".backup_" + time.Now().Format("20060102_150405")
		fmt.Printf("⚠️ 检测到文件 %s 异常或表头不匹配。\n", fileName)
		fmt.Printf("🔧 正在执行自愈：将旧文件安全备份为 %s...\n", backupName)
		_ = os.Rename(fileName, backupName)
	}

	fmt.Printf("ℹ️  正在创建/重置全新的: %s\n", fileName)
	file, err := os.OpenFile(fileName, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		fmt.Printf("❌ 创建文件 %s 失败: %v\n", fileName, err)
		return
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	if err := writer.Write(headers); err != nil {
		fmt.Printf("❌ 写入 %s 表头失败: %v\n", fileName, err)
		return
	}
	writer.Flush()
	fmt.Printf("✅ 已创建新文件并写入最新 10 列表头: %s\n", fileName)
}

func fetchAndSaveCryptoData(p *message.Printer, caser cases.Caser, loc *time.Location) bool {
	requestedCoins := []string{
		"bitcoin", "ethereum", "ripple",
		"solana", "cosmos", "cardano", "polkadot", "avalanche-2", "near", "pax-gold",
		"starknet", "polygon-ecosystem-token",
		"celestia", "neutron-3", "agoric", "persistence", "juno-network",
	}

	coinList := strings.Join(requestedCoins, ",")
	url := fmt.Sprintf("https://api.coingecko.com/api/v3/coins/markets?vs_currency=usd&ids=%s&order=market_cap_desc&per_page=100&page=1&sparkline=false", coinList)

	resp, err := doRequest(url)
	if err != nil {
		fmt.Printf("❌ [Crypto] 网络请求失败: %v\n", err)
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		fmt.Println("❌ [Crypto] API 触发限流 (429)，重试后仍失败。")
		return false
	}
	if resp.StatusCode != http.StatusOK {
		fmt.Printf("❌ [Crypto] API 返回异常状态码: %d\n", resp.StatusCode)
		return false
	}

	limitedReader := io.LimitReader(resp.Body, int64(maxBytes))
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		fmt.Printf("❌ [Crypto] 读取数据失败: %v\n", err)
		return false
	}

	var results []CoinData
	if err := json.Unmarshal(body, &results); err != nil {
		fmt.Printf("❌ [Crypto] 解析 JSON 失败: %v\n", err)
		return false
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].MarketCap > results[j].MarketCap
	})

	fmt.Println("📋 【Crypto 现货数据 (已按市值降序排列)】")
	fmt.Printf("📥 请求: %d 个 | ✅ 获取: %d 个\n", len(requestedCoins), len(results))

	file, err := os.OpenFile(cryptoFileName, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		fmt.Printf("❌ [Crypto] 无法打开 CSV 文件: %v\n", err)
		return false
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	defer writer.Flush()
	nowStr := time.Now().In(loc).Format("2006-01-02 15:04:05")

	for _, coin := range results {
		priceStr := p.Sprintf("$%.2f", coin.CurrentPrice)
		volumeStr := p.Sprintf("$%.2f", coin.TotalVolume)
		marketCapStr := p.Sprintf("$%.2f", coin.MarketCap)

		change1dStr := "N/A"
		if coin.Change1d != nil {
			change1dStr = fmt.Sprintf("%+.2f%%", *coin.Change1d)
		}

		mcapChange1dStr := "N/A"
		if coin.MarketCapChange1d != nil {
			mcapChange1dStr = fmt.Sprintf("%+.2f%%", *coin.MarketCapChange1d)
		}

		fmt.Printf("  %-12s | %-6s | %10s | %10s | %14s | %10s | %14s | %8s\n",
			caser.String(coin.ID), strings.ToUpper(coin.Symbol),
			priceStr, change1dStr, marketCapStr, mcapChange1dStr, volumeStr, "N/A")

		change1dVal := "N/A"
		if coin.Change1d != nil {
			change1dVal = fmt.Sprintf("%.2f", *coin.Change1d)
		}

		mcapChange1dVal := "N/A"
		if coin.MarketCapChange1d != nil {
			mcapChange1dVal = fmt.Sprintf("%.2f", *coin.MarketCapChange1d)
		}

		record := []string{
			nowStr, "Crypto", coin.ID, strings.ToUpper(coin.Symbol),
			fmt.Sprintf("%.2f", coin.CurrentPrice),
			change1dVal,
			fmt.Sprintf("%.2f", coin.MarketCap),
			mcapChange1dVal,
			fmt.Sprintf("%.2f", coin.TotalVolume),
			"N/A",
		}
		writer.Write(record)
	}

	if err := writer.Error(); err != nil {
		fmt.Printf("❌ [Crypto] CSV 刷入磁盘失败: %v\n", err)
		return false
	}
	fmt.Println("💾 [Crypto] 数据已成功追加。")
	return true
}
