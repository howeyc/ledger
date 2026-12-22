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

// portfolioDayChange renders a portfolio and returns the day "Pct Chg" cell of each row by row name.
func portfolioDayChange(t *testing.T, journal string, stocks []stockConfig, quotes map[string]avQuote) map[string]string {
	t.Helper()

	oldFile, oldConfig := ledgerFilePath, portfolioConfigData
	t.Cleanup(func() { ledgerFilePath, portfolioConfigData = oldFile, oldConfig })

	ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
	if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}
	portfolioConfigData = portfolioConfigStruct{Portfolios: []portfolioStruct{{Name: "test", Stocks: stocks}}}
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
		// Name, Cost, Market Value, Price, Pct Chg, ...
		cells := strings.Split(row, "</td>")
		if len(cells) < 5 {
			continue
		}
		name := strings.TrimSpace(tags.ReplaceAllString(cells[0], ""))
		got[name] = strings.TrimSpace(tags.ReplaceAllString(cells[4], ""))
	}
	return got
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
