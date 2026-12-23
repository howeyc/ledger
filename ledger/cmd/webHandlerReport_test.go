package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestLeaderboardAccounts(t *testing.T) {
	oldFile, oldConfig := ledgerFilePath, reportConfigData
	defer func() { ledgerFilePath, reportConfigData = oldFile, oldConfig }()

	reportConfigData = reportConfigStruct{Reports: []reportConfig{
		{Name: "test", Chart: "leaderboard", DateRange: "all time", Accounts: []string{"Expenses:*"}},
	}}

	tests := []struct {
		name     string
		postings string
		want     []string
	}{
		{"three accounts", "    Expenses:Rent  500\n    Expenses:Food  300\n    Expenses:Travel  200\n",
			[]string{"Rent 500 (100%)", "Food 300 (60%)", "Travel 200 (40%)"}},
		{"single account", "    Expenses:Rent  500\n",
			[]string{"Rent 500 (100%)"}},
		{"small accounts stay hidden", "    Expenses:Rent  1000\n    Expenses:Food  60\n    Expenses:Travel  50\n    Expenses:Fees  10\n",
			[]string{"Rent 1000 (100%)", "Food 60 (6%)"}},
		{"no matching accounts", "    Assets:Savings  500\n", nil},
	}

	tags := regexp.MustCompile(`<[^>]+>`)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
			journal := "2020/01/02 Payee\n" + tc.postings + "    Assets:Bank\n"
			if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequest("GET", "/report/test", http.NoBody)
			req.SetPathValue("reportName", "test")
			rec := httptest.NewRecorder()
			reportHandler(rec, req)
			if rec.Code != 200 {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}

			// The first table is the leaderboard, the second lists the transactions
			_, body, _ := strings.Cut(rec.Body.String(), "<tbody>")
			body, _, _ = strings.Cut(body, "</tbody>")
			var got []string
			for _, row := range strings.Split(body, "</tr>") {
				if text := strings.Fields(tags.ReplaceAllString(row, " ")); len(text) > 0 {
					got = append(got, strings.Join(text, " "))
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
