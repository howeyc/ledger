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

func TestLeaderboardAmountsArePositive(t *testing.T) {
	oldFile, oldConfig := ledgerFilePath, reportConfigData
	defer func() { ledgerFilePath, reportConfigData = oldFile, oldConfig }()

	calc := func(name, operation, account string) []calculatedAccount {
		return []calculatedAccount{{Name: name, AccountOperations: []accountOp{{Name: account, Operation: operation}}}}
	}

	tests := []struct {
		name     string
		accounts []string
		calc     []calculatedAccount
		postings string
		want     []string
	}{
		{"income", []string{"Income:*"}, nil,
			"    Income:Bonus  -1000\n    Income:Salary  -5000\n",
			[]string{"Salary 5000 (100%)", "Bonus 1000 (20%)"}},
		{"income total", []string{"Income"}, nil,
			"    Income:Bonus  -1000\n    Income:Salary  -5000\n",
			[]string{"Income 6000 (100%)"}},
		{"account matched twice", []string{"Income:*", "Income:Salary"}, nil,
			"    Income:Salary  -5000\n",
			[]string{"Salary 5000 (100%)", "Salary 5000 (100%)"}},
		{"income and a loss", []string{"Income:*"}, nil,
			"    Income:Salary  -5000\n    Income:Trading  300\n",
			[]string{"Salary 5000 (100%)", "Trading 300 (6%)"}},
		{"income and expenses", []string{"Income", "Expenses"}, nil,
			"    Income:Salary  -5000\n    Expenses:Rent  2000\n",
			[]string{"Income 5000 (100%)", "Expenses 2000 (40%)"}},
		{"expenses and a refund", []string{"Expenses:*"}, nil,
			"    Expenses:Rent  500\n    Expenses:Food  300\n    Expenses:Travel  -800\n",
			[]string{"Travel 800 (100%)", "Rent 500 (62%)", "Food 300 (37%)"}},
		{"only a refund", []string{"Expenses:*"}, nil,
			"    Expenses:Travel  -200\n",
			[]string{"Travel 200 (100%)"}},
		{"assets and liabilities", []string{"Assets:Savings", "Liabilities"}, nil,
			"    Assets:Savings  500\n    Liabilities:Visa  -2000\n",
			[]string{"Liabilities 2000 (100%)", "Savings 500 (25%)"}},
		{"calculated account named Income", nil, calc("Income", "+", "Income:Salary"),
			"    Income:Salary  -5000\n",
			[]string{"Income 5000 (100%)"}},
		{"calculated deficit", nil, calc("Savings", "-", "Expenses"),
			"    Expenses:Rent  500\n",
			[]string{"Savings 500 (100%)"}},
		{"all zero", []string{"Income:*"}, nil,
			"    Income:Salary  -5000\n    Income:Salary  5000\n", nil},
	}

	tags := regexp.MustCompile(`<[^>]+>`)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reportConfigData = reportConfigStruct{Reports: []reportConfig{{
				Name: "test", Chart: "leaderboard", DateRange: "all time",
				Accounts: tc.accounts, CalculatedAccounts: tc.calc,
			}}}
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

func TestCalculatedAccountOtherAccount(t *testing.T) {
	oldFile, oldConfig := ledgerFilePath, reportConfigData
	defer func() { ledgerFilePath, reportConfigData = oldFile, oldConfig }()

	// Income is 4000 in January, has no transactions in February, 6000 in
	// March, and is paid and reversed in April. Rent is 3000 every month.
	journal := `2020/01/05 Employer
    Assets:Bank    4000
    Income:Salary

2020/01/10 Landlord
    Expenses:Rent  3000
    Assets:Bank

2020/02/10 Landlord
    Expenses:Rent  3000
    Assets:Bank

2020/03/05 Employer
    Assets:Bank    6000
    Income:Salary

2020/03/10 Landlord
    Expenses:Rent  3000
    Assets:Bank

2020/04/05 Employer
    Assets:Bank    4000
    Income:Salary

2020/04/10 Landlord
    Expenses:Rent  3000
    Assets:Bank

2020/04/20 Employer reversal
    Assets:Bank    -4000
    Income:Salary
`
	ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
	if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		op   accountOp
		want []string
	}{
		// 3000/4000, no income, 3000/6000, income nets to zero
		{"divide", accountOp{Name: "Expenses", Operation: "/", SubAccount: "Income"},
			[]string{"0.75", "0.00", "0.50", "0.00"}},
		{"multiply", accountOp{Name: "Expenses", Operation: "*", SubAccount: "Income", MultiplicationFactor: 0.001},
			[]string{"12000.00", "0.00", "18000.00", "0.00"}},
		{"factor without other account", accountOp{Name: "Expenses", Operation: "*", MultiplicationFactor: 0.5},
			[]string{"1500.00", "1500.00", "1500.00", "1500.00"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reportConfigData = reportConfigStruct{Reports: []reportConfig{{
				Name: "test", Chart: "bar", DateRange: "all time", DateFreq: "Monthly",
				CalculatedAccounts: []calculatedAccount{{Name: "Calc", AccountOperations: []accountOp{tc.op}}},
			}}}

			req := httptest.NewRequest("GET", "/report/test", http.NoBody)
			req.SetPathValue("reportName", "test")
			rec := httptest.NewRecorder()
			reportHandler(rec, req)
			if rec.Code != 200 {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}

			_, body, _ := strings.Cut(rec.Body.String(), `label: "Calc"`)
			_, body, _ = strings.Cut(body, "data: [")
			body, _, _ = strings.Cut(body, "]")
			var got []string
			for _, value := range strings.Split(body, ",") {
				if value = strings.Trim(value, "\" \n"); value != "" {
					got = append(got, value)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
