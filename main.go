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
	tradFiFileName = "tradfi_history.csv"
	intervalDays   = 1
)

var httpClient = &http.Client{
	Timeout: 15 * time.Second,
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

type TradFiAsset struct {
	Symbol string
	Name   string
}

func main() {
	loc := time.FixedZone("UTC+8", 8*3600)
	p := message.NewPrinter(language.English)
	caser := cases.Title(language.English)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	fmt.Println("================================================================================")
	fmt.Println(" 🌍 全球宏观与加密资产全景监控程序 (v8.1 1天维度对齐版)")
	fmt.Printf(" 💾 加密现货数据保存至: %s\n", cryptoFileName)
	fmt.Printf(" 💾 传统金融现货数据保存至: %s\n", tradFiFileName)
	fmt.Println("================================================================================\n")

	headers := []string{
		"采集时间 (UTC+8)", "类别", "代码/ID", "名称/符号",
		"价格 (USD)", "1天价格涨幅 (%)", "24h体量 (USD)", "1天体量涨幅 (%)", "市值 (USD)", "1天市值涨幅 (%)",
	}

	repairAndEnsureCSV(cryptoFileName, headers)
	repairAndEnsureCSV(tradFiFileName, headers)

	for {
		fmt.Printf("\n[%s] 🚀 正在发起双引擎网络请求，请稍候...\n", time.Now().In(loc).Format("2006-01-02 15:04:05"))

		successCrypto := fetchAndSaveCryptoData(p, caser, loc)
		successTradFi := fetchAndSaveTradFiData(p, caser, loc)

		now := time.Now().In(loc)
		nextRun := now.Add(time.Duration(intervalDays) * 24 * time.Hour)
		duration := nextRun.Sub(now)

		if duration <= 0 {
			duration = 24 * time.Hour
		}

		fmt.Println("--------------------------------------------------------------------------------")
		if successCrypto && successTradFi {
			fmt.Printf("✅ 双引擎任务均成功完成。程序将休眠，等待下次执行。\n")
		} else {
			fmt.Printf("⚠️ 部分或全部任务失败。程序仍将休眠，等待下个周期重试。\n")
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
		"bitcoin", "ethereum", "solana", "cosmos", "cardano",
		"polkadot", "avalanche-2", "near", "pax-gold",
		"starknet", "polygon-ecosystem-token", 
		"celestia", "neutron-3", "agoric", "persistence",
		"juno-network",
	}

	coinList := strings.Join(requestedCoins, ",")
	url := fmt.Sprintf("https://api.coingecko.com/api/v3/coins/markets?vs_currency=usd&ids=%s&order=market_cap_desc&per_page=100&page=1&sparkline=false", coinList)

	resp, err := httpClient.Get(url)
	if err != nil {
		fmt.Printf("❌ [Crypto] 网络请求失败: %v\n", err)
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		fmt.Println("❌ [Crypto] API 触发限流 (429)。")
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

		fmt.Printf("  %-12s | %-6s | %10s | %10s | %14s | %8s | %14s | %10s\n",
			caser.String(coin.ID), strings.ToUpper(coin.Symbol),
			priceStr, change1dStr, volumeStr, "N/A", marketCapStr, mcapChange1dStr)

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
			fmt.Sprintf("%.2f", coin.TotalVolume),
			"N/A", 
			fmt.Sprintf("%.2f", coin.MarketCap),
			mcapChange1dVal,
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

func fetchAndSaveTradFiData(p *message.Printer, caser cases.Caser, loc *time.Location) bool {
	tradFiAssets := []TradFiAsset{
		{Symbol: "XAUUSD=X", Name: "现货黄金"},
		{Symbol: "XAGUSD=X", Name: "现货白银"},
		{Symbol: "MSTR", Name: "微策略(MSTR)"},
		{Symbol: "IBIT", Name: "贝莱德BTC ETF"},
		{Symbol: "FBTC", Name: "富达BTC ETF"},
		{Symbol: "GBTC", Name: "灰度BTC ETF"},
		{Symbol: "ETHA", Name: "贝莱德ETH ETF"},
		{Symbol: "FETH", Name: "富达ETH ETF"},
		{Symbol: "ETHE", Name: "灰度ETH ETF"},
		{Symbol: "ARKK", Name: "ARKK创新ETF"},
		{Symbol: "CRCL", Name: "Circle (USDC发行方，已上线)"},
		{Symbol: "FXI", Name: "中国大盘ETF"},
	}

	symbols := make([]string, 0, len(tradFiAssets))
	for _, asset := range tradFiAssets {
		symbols = append(symbols, asset.Symbol)
	}
	symbolList := strings.Join(symbols, ",")

	url := fmt.Sprintf("https://query1.finance.yahoo.com/v7/finance/quote?symbols=%s", symbolList)
	resp, err := httpClient.Get(url)
	if err != nil {
		fmt.Printf("❌ [TradFi] 网络请求失败: %v\n", err)
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		fmt.Printf("❌ [TradFi] API 返回异常状态码: %d\n", resp.StatusCode)
		return false
	}

	limitedReader := io.LimitReader(resp.Body, int64(maxBytes))
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		fmt.Printf("❌ [TradFi] 读取数据失败: %v\n", err)
		return false
	}

	var yfResp struct {
		QuoteResponse struct {
			Result []struct {
				Symbol                   string  `json:"symbol"`
				RegularMarketPrice       float64 `json:"regularMarketPrice"`
				RegularMarketChangePercent float64 `json:"regularMarketChangePercent"` // 这就是 1 天涨跌幅
				RegularMarketVolume      float64 `json:"regularMarketVolume"`
				MarketCap                float64 `json:"marketCap"`
			} `json:"result"`
			Error interface{} `json:"error"`
		} `json:"quoteResponse"`
	}

	if err := json.Unmarshal(body, &yfResp); err != nil {
		fmt.Printf("❌ [TradFi] 解析 JSON 失败: %v\n", err)
		return false
	}

	if yfResp.QuoteResponse.Error != nil {
		fmt.Printf("❌ [TradFi] API 返回业务错误: %v\n", yfResp.QuoteResponse.Error)
		return false
	}

	fmt.Println("📋 【TradFi 现货数据 (按宏观相关性顺序)】")
	fmt.Printf("📥 请求: %d 个 | ✅ 获取: %d 个\n", len(tradFiAssets), len(yfResp.QuoteResponse.Result))

	file, err := os.OpenFile(tradFiFileName, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		fmt.Printf("❌ [TradFi] 无法打开 CSV 文件: %v\n", err)
		return false
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	defer writer.Flush()
	nowStr := time.Now().In(loc).Format("2006-01-02 15:04:05")

	for _, asset := range tradFiAssets {
		var found bool
		var price, vol, mcap, change1d float64
		
		for _, item := range yfResp.QuoteResponse.Result {
			if item.Symbol == asset.Symbol {
				found = true
				price = item.RegularMarketPrice
				vol = item.RegularMarketVolume
				mcap = item.MarketCap
				change1d = item.RegularMarketChangePercent
				break
			}
		}

		if !found || price == 0 {
			record := []string{nowStr, "TradFi", asset.Symbol, asset.Name, "N/A", "N/A", "N/A", "N/A", "N/A", "N/A"}
			writer.Write(record)
			continue
		}

		change1dStr := fmt.Sprintf("%+.2f%%", change1d)

		fmt.Printf("  %-10s | %-14s | %10s | %10s | %14s | %8s | %14s | %10s\n",
			asset.Symbol, asset.Name,
			p.Sprintf("$%.2f", price), change1dStr,
			p.Sprintf("$%.0f", vol), "N/A",
			p.Sprintf("$%.0f", mcap), change1dStr)

		record := []string{
			nowStr, "TradFi", asset.Symbol, asset.Name,
			fmt.Sprintf("%.2f", price),
			fmt.Sprintf("%.2f", change1d),
			fmt.Sprintf("%.0f", vol),
			"N/A", 
			fmt.Sprintf("%.0f", mcap),
			fmt.Sprintf("%.2f", change1d), 
		}
		writer.Write(record)
	}

	if err := writer.Error(); err != nil {
		fmt.Printf("❌ [TradFi] CSV 刷入磁盘失败: %v\n", err)
		return false
	}
	fmt.Println("💾 [TradFi] 数据已成功追加。")
	return true
}
