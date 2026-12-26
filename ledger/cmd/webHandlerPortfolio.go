package cmd

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/howeyc/ledger"
)

func portfolioHandler(w http.ResponseWriter, r *http.Request) {
	portfolioName := r.PathValue("portfolioName")

	var portfolio portfolioStruct
	for _, port := range portfolioConfigData.Portfolios {
		if port.Name == portfolioName {
			portfolio = port
		}
	}

	t, err := loadTemplates("templates/template.portfolio.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	trans, terr := getTransactions()
	if terr != nil {
		http.Error(w, terr.Error(), 500)
		return
	}
	balances := ledger.GetBalances(trans, []string{})

	type portPageData struct {
		pageData
		PortfolioName string
		ShowDividends bool
		ShowWeight    bool
	}

	var pData portPageData
	pData.Init()
	pData.Transactions = trans
	pData.PortfolioName = portfolioName
	pData.ShowDividends = portfolio.ShowDividends
	pData.ShowWeight = portfolio.ShowWeight

	sectionTotals := make(map[string]stockInfo)
	siChan := make(chan stockInfo)

	for _, stock := range portfolio.Stocks {
		go func(name, account, symbol, securityType, section string, shares float64) {
			si := stockInfo{Name: name,
				Section: section,
				Ticker:  symbol,
				Shares:  shares}
			for _, bal := range balances {
				if account == bal.Name {
					si.Cost, _ = bal.Balance.Float64()
				}
			}

			cprice := si.Cost / si.Shares
			var sprice, sclose float64
			switch securityType {
			case "Stock", "Fund":
				quote, qerr := fundQuote(symbol)
				if qerr == nil {
					sprice = quote.Last
					sclose = quote.PreviousClose
				}
				si.NoPrice = cmp.Or(sprice, sclose) == 0
				if portfolio.ShowDividends {
					div := fundAnnualDividends(symbol)
					si.AnnualDividends = div * shares
				}
			case "Crypto":
				quote, qerr := cryptoQuote(symbol)
				if qerr == nil {
					sprice = quote.Last
					sclose = quote.PreviousClose
				}
				si.NoPrice = cmp.Or(sprice, sclose) == 0
			case "Cash":
				sprice = 1
				sclose = 1
				cprice = 1
				si.Shares = si.Cost
			default:
				sprice = cprice
				sclose = cprice
			}

			if sprice == 0 {
				sprice = sclose
			}

			si.Price = sprice
			si.MarketValue = si.Shares * si.Price
			si.GainLossOverall = si.MarketValue - si.Cost
			si.PriceChangeDay = sprice - sclose
			si.PriceChangePctDay = (si.PriceChangeDay / sclose) * 100.0
			si.PriceChangeOverall = sprice - cprice
			si.PriceChangePctOverall = (si.PriceChangeOverall / cprice) * 100.0
			si.GainLossDay = si.Shares * si.PriceChangeDay
			si.AnnualYield = (si.AnnualDividends / si.MarketValue) * 100
			siChan <- si
		}(stock.Name, stock.Account, stock.Ticker, stock.SecurityType, stock.Section, stock.Shares)
	}
	for range portfolio.Stocks {
		pData.Stocks = append(pData.Stocks, <-siChan)
	}

	stotal := stockInfo{Name: "Total", Section: "zzzTotal", Type: "Total"}
	for _, si := range pData.Stocks {
		sectionInfo := sectionTotals[si.Section]
		sectionInfo.Name = si.Section
		sectionInfo.Section = si.Section
		sectionInfo.Type = "Section Total"
		sectionInfo.Ticker = "zzz"
		for _, total := range []*stockInfo{&sectionInfo, &stotal} {
			total.Cost += si.Cost
			total.AnnualDividends += si.AnnualDividends
			if si.NoPrice {
				continue
			}
			total.MarketValue += si.MarketValue
			total.GainLossOverall += si.GainLossOverall
			total.GainLossDay += si.GainLossDay
			total.pricedDividends += si.AnnualDividends
		}
		sectionTotals[si.Section] = sectionInfo
	}
	// Day change is relative to the previous close, which is zero until quotes are loaded
	if prevValue := stotal.MarketValue - stotal.GainLossDay; prevValue != 0 {
		stotal.PriceChangePctDay = (stotal.GainLossDay / prevValue) * 100.0
	}
	// Holdings without a price have a cost, but no gain to compare it with
	if pricedCost := stotal.MarketValue - stotal.GainLossOverall; pricedCost != 0 {
		stotal.PriceChangePctOverall = (stotal.GainLossOverall / pricedCost) * 100.0
	}
	if stotal.MarketValue != 0 {
		stotal.AnnualYield = (stotal.pricedDividends / stotal.MarketValue) * 100
	}
	pData.Stocks = append(pData.Stocks, stotal)

	for _, sectionInfo := range sectionTotals {
		if prevValue := sectionInfo.MarketValue - sectionInfo.GainLossDay; prevValue != 0 {
			sectionInfo.PriceChangePctDay = (sectionInfo.GainLossDay / prevValue) * 100.0
		}
		if pricedCost := sectionInfo.MarketValue - sectionInfo.GainLossOverall; pricedCost != 0 {
			sectionInfo.PriceChangePctOverall = (sectionInfo.GainLossOverall / pricedCost) * 100.0
		}
		if sectionInfo.MarketValue != 0 {
			sectionInfo.AnnualYield = (sectionInfo.pricedDividends / sectionInfo.MarketValue) * 100
		}

		for i, si := range pData.Stocks {
			if si.Section == sectionInfo.Name {
				pData.Stocks[i].Weight = (si.MarketValue / sectionInfo.MarketValue) * 100
			}
		}
		if stotal.MarketValue != 0 {
			sectionInfo.Weight = (sectionInfo.MarketValue / stotal.MarketValue) * 100
		}

		pData.Stocks = append(pData.Stocks, sectionInfo)
	}

	slices.SortFunc(pData.Stocks, func(a, b stockInfo) int {
		return cmp.Or(
			strings.Compare(a.Section, b.Section),
			strings.Compare(a.Ticker, b.Ticker),
		)
	})

	err = t.Execute(w, pData)
	if err != nil {
		http.Error(w, err.Error(), 500)
	}
}
