package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/patrickmn/go-cache"
)

// portfolioRows renders a portfolio and returns the text of the cells after the name of each row by row name.
func portfolioRows(t *testing.T, journal string, portfolio portfolioStruct, quotes map[string]avQuote) map[string]string {
	t.Helper()

	oldFile, oldConfig := ledgerFilePath, portfolioConfigData
	t.Cleanup(func() { ledgerFilePath, portfolioConfigData = oldFile, oldConfig })

	ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
	if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}
	portfolio.Name = "test"
	portfolioConfigData = portfolioConfigStruct{Portfolios: []portfolioStruct{portfolio}}
	// Cached quotes keep the handler off the network
	for symbol, quote := range quotes {
		avqCache.Set(symbol, quote, cache.NoExpiration)
		t.Cleanup(func() { avqCache.Delete(symbol) })
	}

	req := httptest.NewRequest("GET", "/portfolio/test", http.NoBody)
	req.SetPathValue("portfolioName", "test")
	rec := httptest.NewRecorder()
	portfolioHandler(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}

	_, body, _ := strings.Cut(rec.Body.String(), "<tbody>")
	body, _, _ = strings.Cut(body, "</tbody>")
	tags := regexp.MustCompile(`<[^>]+>`)
	got := make(map[string]string)
	for _, row := range strings.Split(body, "</tr>") {
		name, cells, _ := strings.Cut(row, "</td>")
		if name = strings.TrimSpace(tags.ReplaceAllString(name, "")); name != "" {
			got[name] = strings.Join(strings.Fields(tags.ReplaceAllString(cells, " ")), " ")
		}
	}
	return got
}

// portfolioDayChange renders a portfolio and returns the day "Pct Chg" cell of each row by row name.
func portfolioDayChange(t *testing.T, journal string, stocks []stockConfig, quotes map[string]avQuote) map[string]string {
	t.Helper()

	got := portfolioRows(t, journal, portfolioStruct{Stocks: stocks}, quotes)
	for name, row := range got {
		// Cost, Market Value, Price, Pct Chg, ...
		got[name] = strings.Fields(row)[3]
	}
	return got
}

func checkRows(t *testing.T, got, want map[string]string) {
	t.Helper()
	for name, row := range want {
		if got[name] != row {
			t.Errorf("%s: got %q, want %q", name, got[name], row)
		}
	}
}

func TestPortfolioDayChange(t *testing.T) {
	journal := `2020/01/02 Buy
    Assets:Up         1000.00
    Assets:Down        800.00
    Assets:Savings    2000.00
    Assets:House      4000.00
    Assets:Unquoted    500.00
    Equity:Opening
`
	got := portfolioDayChange(t, journal, []stockConfig{
		{Name: "Up", Ticker: "UP", Account: "Assets:Up", SecurityType: "Stock", Section: "Tech", Shares: 10},
		{Name: "Down", Ticker: "DOWN", Account: "Assets:Down", SecurityType: "Fund", Section: "Tech", Shares: 5},
		{Name: "Savings", Account: "Assets:Savings", SecurityType: "Cash", Section: "Other"},
		{Name: "House", Account: "Assets:House", Section: "Other", Shares: 1},
		{Name: "Unquoted", Ticker: "UNQUOTED", Account: "Assets:Unquoted", SecurityType: "Stock", Section: "Pending", Shares: 1},
	}, map[string]avQuote{
		"UP":       {PreviousClose: 500, Last: 505},
		"DOWN":     {PreviousClose: 200, Last: 160},
		"UNQUOTED": {},
	})

	// Value yesterday: Up 10*500 = 5000, Down 5*200 = 1000, Savings 2000, House 4000.
	// Gain today: Up +50, Down -200.
	want := map[string]string{
		"Up":      "1.00",
		"Down":    "-20.00",
		"Tech":    "-2.50", // -150 / 6000
		"Other":   "0.00",
		"Pending": "0.00",  // nothing to compare with
		"Total":   "-1.25", // -150 / 12000
	}
	for name, pct := range want {
		if got[name] != pct {
			t.Errorf("%s: day change %q, want %q", name, got[name], pct)
		}
	}
}

// Quotes load in the background, so the first view of a portfolio can have none.
func TestPortfolioDayChangeNoQuotes(t *testing.T) {
	journal := "2020/01/02 Buy\n    Assets:Unquoted    500.00\n    Equity:Opening\n"
	got := portfolioDayChange(t, journal, []stockConfig{
		{Name: "Unquoted", Ticker: "UNQUOTED", Account: "Assets:Unquoted", SecurityType: "Stock", Section: "Pending", Shares: 1},
	}, map[string]avQuote{"UNQUOTED": {}})

	for _, name := range []string{"Pending", "Total"} {
		if got[name] != "0.00" {
			t.Errorf("%s: day change %q, want 0.00", name, got[name])
		}
	}
}

func TestPortfolioCrypto(t *testing.T) {
	const quote = `{"open":"48000.00","last":"49273.90","volume":"5436.19"}`
	// Cost, Market Value, Price, Pct Chg, Gain / Loss, Ovr Pct Chg, Gain / Loss
	noPrice := map[string]string{
		"BTC":    "500.00 - - - - - -",
		"Crypto": "500.00 0.00 0.00 0.00 0.00 0.00 0.00",
		"Cash":   "1000.00 1000.00 1.00 0.00 0.00 0.00 0.00",
		"Total":  "1500.00 1000.00 0.00 0.00 0.00 0.00 0.00",
	}
	tests := []struct {
		name   string
		status int
		body   string
		want   map[string]string
	}{
		{"quote", 200, quote, map[string]string{
			"BTC":    "500.00 492.74 49273.90 2.65 12.74 -1.45 -7.26",
			"Crypto": "500.00 492.74 0.00 2.65 12.74 -1.45 -7.26",
			"Total":  "1500.00 1492.74 0.00 0.86 12.74 -0.48 -7.26", // 12.74 / 1480, -7.26 / 1500
		}},
		{"service switched off", 503, `{"message":"Coinbase Pro API is deprecated."}`, noPrice},
		{"error status with a quote", 503, quote, noPrice},
		{"no last price", 200, `{"open":"48000.00","volume":"5436.19"}`, noPrice},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/products/BTC-USD/stats" {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			oldURL := coinbaseURL
			defer func() { coinbaseURL = oldURL }()
			coinbaseURL = srv.URL

			journal := "2020/01/02 Buy\n    Assets:BTC  500.00\n    Assets:Cash  1000.00\n    Equity:Opening\n"
			got := portfolioRows(t, journal, portfolioStruct{Stocks: []stockConfig{
				{Name: "BTC", Ticker: "BTC-USD", Account: "Assets:BTC", SecurityType: "Crypto", Section: "Crypto", Shares: 0.01},
				{Name: "Cash", Account: "Assets:Cash", SecurityType: "Cash", Section: "Bank"},
			}}, nil)
			checkRows(t, got, tc.want)
		})
	}
}

func TestPortfolioMissingPrices(t *testing.T) {
	for symbol, dividend := range map[string]float64{"UNPRICED": 3, "PRICED": 5, "CLOSED": 5} {
		avdCache.Set(symbol, dividend, cache.NoExpiration)
		t.Cleanup(func() { avdCache.Delete(symbol) })
	}
	journal := `2020/01/02 Buy
    Assets:Unpriced   1000.00
    Assets:Priced     2000.00
    Assets:Savings     500.00
    Equity:Opening
`
	unpriced := stockConfig{Name: "Unpriced", Ticker: "UNPRICED", Account: "Assets:Unpriced", SecurityType: "Stock", Section: "Tech", Shares: 10}
	priced := stockConfig{Name: "Priced", Ticker: "PRICED", Account: "Assets:Priced", SecurityType: "Stock", Section: "Tech", Shares: 10}
	closed := stockConfig{Name: "Closed", Ticker: "CLOSED", Account: "Assets:Priced", SecurityType: "Stock", Section: "Tech", Shares: 10}
	savings := stockConfig{Name: "Savings", Account: "Assets:Savings", SecurityType: "Cash", Section: "Bank"}
	quotes := map[string]avQuote{"UNPRICED": {}, "PRICED": {PreviousClose: 240, Last: 250}, "CLOSED": {PreviousClose: 240}}

	// Cost, Market Value, Weight, Annual Dividends, Annual Yield, Price, Pct Chg, Gain / Loss, Ovr Pct Chg, Gain / Loss
	tests := []struct {
		name   string
		stocks []stockConfig
		want   map[string]string
	}{
		{"some", []stockConfig{unpriced, priced, savings}, map[string]string{
			"Unpriced": "1000.00 - - 30.00 - - - - - -",
			"Priced":   "2000.00 2500.00 100.00 50.00 2.00 250.00 4.17 100.00 25.00 500.00",
			"Tech":     "3000.00 2500.00 83.33 80.00 2.00 0.00 4.17 100.00 25.00 500.00", // 50 / 2500, 500 / 2000
			"Savings":  "500.00 500.00 100.00 0.00 0.00 1.00 0.00 0.00 0.00 0.00",
			"Total":    "3500.00 3000.00 0.00 80.00 1.67 0.00 3.45 100.00 20.00 500.00", // 50 / 3000, 500 / 2500
		}},
		{"previous close only", []stockConfig{closed}, map[string]string{
			"Closed": "2000.00 2400.00 100.00 50.00 2.08 240.00 0.00 0.00 20.00 400.00",
			"Total":  "2000.00 2400.00 0.00 50.00 2.08 0.00 0.00 0.00 20.00 400.00",
		}},
		{"all", []stockConfig{unpriced}, map[string]string{
			"Unpriced": "1000.00 - - 30.00 - - - - - -",
			"Tech":     "1000.00 0.00 0.00 30.00 0.00 0.00 0.00 0.00 0.00 0.00",
			"Total":    "1000.00 0.00 0.00 30.00 0.00 0.00 0.00 0.00 0.00 0.00",
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := portfolioRows(t, journal, portfolioStruct{ShowDividends: true, ShowWeight: true, Stocks: tc.stocks}, quotes)
			checkRows(t, got, tc.want)
		})
	}
}
