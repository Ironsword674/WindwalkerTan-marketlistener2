package main

import (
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
	maxBytes     = 5 * 1024 * 1024
	reportsDir   = "reports" 
	intervalDays = 1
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
	fmt.Println(" 🌍 8大主流加密资产宏观监控 (v10.0 月报归档版)")
	fmt.Printf(" 💾 月度简报 (TXT格式) 保存至: %s/ 目录下\n", reportsDir)
	if isCI {
		fmt.Println(" 🤖 运行模式: GitHub Actions (单次执行后自动退出)")
	} else {
		fmt.Println(" 💻 运行模式: 本地/服务器 (长期驻留运行)")
	}
	fmt.Println("================================================================================\n")

	if err := os.MkdirAll(reportsDir, 0755); err != nil {
		fmt.Printf("❌ 无法创建 %s 目录: %v\n", reportsDir, err)
		return
	}

	for {
		fmt.Printf("\n[%s] 🚀 正在发起网络请求，请稍候...\n", time.Now().In(loc).Format("2006-01-02 15:04:05"))

		success := fetchAndSaveMacroData(p, caser, loc)

		if isCI {
			if success {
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
		if success {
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

func fetchAndSaveMacroData(p *message.Printer, caser cases.Caser, loc *time.Location) bool {
	requestedCoins := []string{
		"bitcoin", "ethereum", "solana", "near", 
		"avalanche-2", "cosmos", "polkadot", "cardano",
	}

	coinList := strings.Join(requestedCoins, ",")
	url := fmt.Sprintf("https://api.coingecko.com/api/v3/coins/markets?vs_currency=usd&ids=%s&order=market_cap_desc&per_page=100&page=1&sparkline=false", coinList)

	resp, err := doRequest(url)
	if err != nil {
		fmt.Printf("❌ [Macro] 网络请求失败: %v\n", err)
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		fmt.Println("❌ [Macro] API 触发限流 (429)，重试后仍失败。")
		return false
	}
	if resp.StatusCode != http.StatusOK {
		fmt.Printf("❌ [Macro] API 返回异常状态码: %d\n", resp.StatusCode)
		return false
	}

	limitedReader := io.LimitReader(resp.Body, int64(maxBytes))
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		fmt.Printf("❌ [Macro] 读取数据失败: %v\n", err)
		return false
	}

	var results []CoinData
	if err := json.Unmarshal(body, &results); err != nil {
		fmt.Printf("❌ [Macro] 解析 JSON 失败: %v\n", err)
		return false
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].MarketCap > results[j].MarketCap
	})

	fmt.Println("📋 【8大主流币种快照 (已按市值降序排列)】")
	fmt.Printf("📥 请求: %d 个 | ✅ 获取: %d 个\n", len(requestedCoins), len(results))

	nowStr := time.Now().In(loc).Format("2006-01-02 15:04:05")
	now := time.Now().In(loc)
	
	filename := fmt.Sprintf("%s/macro_%d_%02d.txt", reportsDir, now.Year(), now.Month())

	var txtBuilder strings.Builder
	txtBuilder.WriteString("\n========================================\n")
	txtBuilder.WriteString(fmt.Sprintf("📅 采集时间: %s (UTC+8)\n", nowStr))
	txtBuilder.WriteString("📊 类别: Macro_Top8 (8大主流币种快照)\n")
	txtBuilder.WriteString("========================================\n")

	for i, coin := range results {
		priceStr := p.Sprintf("$%.2f", coin.CurrentPrice)
		changeStr := "N/A"
		if coin.Change1d != nil {
			changeStr = fmt.Sprintf("%+.2f%%", *coin.Change1d)
		}
		mcapStr := p.Sprintf("$%.0f", coin.MarketCap)

		txtBuilder.WriteString(fmt.Sprintf("%2d. %-15s | 价格: %10s | 24h: %7s | 市值: %15s\n",
			i+1, strings.ToUpper(coin.Symbol), priceStr, changeStr, mcapStr))
	}
	txtBuilder.WriteString("----------------------------------------\n")

	txtFile, err := os.OpenFile(filename, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		fmt.Printf("❌ [TXT] 无法打开/创建文件 %s: %v\n", filename, err)
		return false
	}
	defer txtFile.Close()

	if _, err := txtFile.WriteString(txtBuilder.String()); err != nil {
		fmt.Printf("❌ [TXT] 写入文件失败: %v\n", err)
		return false
	}
	
	fmt.Printf("💾 [TXT] 当日快照已成功追加至: %s\n", filename)
	return true
}
