package cmd

import (
	"html"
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

// "**" finds the accounts without sub accounts. A parent next to them would
// count its money twice.
func TestReportAccountsAtFurthestDepth(t *testing.T) {
	oldFile, oldConfig := ledgerFilePath, reportConfigData
	defer func() { ledgerFilePath, reportConfigData = oldFile, oldConfig }()

	ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
	journal := `2026/03/01 Cafe
    Expenses:Food:Out:Lunch    30.00
    Assets:Bank

2026/03/02 Landlord
    Expenses:Rent             900.00
    Assets:Bank

2026/03/03 Bistro
    Expenses:Food:Out:Dinner   70.00
    Assets:Bank
`
	if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		account string
		want    []string
	}{
		{"Expenses:**", []string{"All", "Dinner", "Lunch", "Rent"}},
		{"Expenses:Food:**", []string{"All", "Dinner", "Lunch"}},
		{"Exp**", []string{"All", "Dinner", "Lunch", "Rent"}}, // also matches Expenses, which has no parent
		{"**", []string{"All", "Bank", "Dinner", "Lunch", "Rent"}},
	}

	tab := regexp.MustCompile(`(?s)<button class="nav-link[^>]*>(.*?)</button>`)
	for _, tc := range tests {
		t.Run(tc.account, func(t *testing.T) {
			reportConfigData = reportConfigStruct{Reports: []reportConfig{{
				Name: "test", Chart: "pie", DateRange: "all time", DateFreq: "Monthly",
				Accounts: []string{tc.account},
			}}}
			// Often enough to notice an answer that changes from one load to the next
			for range 100 {
				req := httptest.NewRequest("GET", "/report/test", http.NoBody)
				req.SetPathValue("reportName", "test")
				rec := httptest.NewRecorder()
				reportHandler(rec, req)

				var got []string
				for _, m := range tab.FindAllStringSubmatch(rec.Body.String(), -1) {
					got = append(got, html.UnescapeString(strings.TrimSpace(m[1])))
				}
				slices.Sort(got)
				if rec.Code != 200 || !slices.Equal(got, tc.want) {
					t.Fatalf("status %d, tabs %q, want %q", rec.Code, got, tc.want)
				}
			}
		})
	}
}

// A tab has to list the postings that its amount in the chart is made of.
func TestReportTabsListOwnPostings(t *testing.T) {
	oldFile, oldConfig := ledgerFilePath, reportConfigData
	defer func() { ledgerFilePath, reportConfigData = oldFile, oldConfig }()

	ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
	journal := `2026/03/01 Garage
    Expenses:Car              200.00
    Assets:Bank

2026/03/02 Gas Station
    Expenses:Car:Fuel          50.00
    Assets:Bank

2026/03/03 Insurer
    Expenses:Car Insurance    600.00
    Assets:Bank

2026/03/04 Client Visit
    Clients:Expenses:Car       70.00
    Assets:Bank

2026/03/05 Supplier
    Expenses:R&D               80.00
    Assets:Bank

2026/03/06 University
    Expenses:R&D Lab           90.00
    Assets:Bank

2026/03/07 Transfer
    Assets:Savings             40.00
    Assets:Bank

2026/03/08 Employer
    Assets:Bank              2000.00
    Income:Salary
`
	if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}

	savings := []calculatedAccount{{Name: "Savings", AccountOperations: []accountOp{
		{Name: "Income", Operation: "+"}, {Name: "Expenses", Operation: "-"},
	}}}
	tests := []struct {
		name     string
		accounts []string
		calc     []calculatedAccount
		want     map[string]string // amounts by tab label, in the order of the file
	}{
		{"accounts at one depth", []string{"Expenses:*"}, nil, map[string]string{
			"All":           "-200.00 200.00 -50.00 50.00 -600.00 600.00 -80.00 80.00 -90.00 90.00",
			"Car":           "200.00 50.00", // 250.00 in the chart
			"Car Insurance": "600.00",
			"R&D":           "80.00",
			"R&D Lab":       "90.00",
		}},
		{"one account", []string{"Expenses:Car"}, nil, map[string]string{
			"All": "-200.00 200.00 -50.00 50.00",
			"Car": "200.00 50.00",
		}},
		{"parent and child", []string{"Expenses:Car", "Expenses:Car:Fuel"}, nil, map[string]string{
			"All":  "-200.00 200.00 -50.00 50.00",
			"Car":  "200.00 50.00",
			"Fuel": "50.00",
		}},
		{"calculated account", []string{"Income", "Expenses"}, savings, map[string]string{
			"All":      "-200.00 200.00 -50.00 50.00 -600.00 600.00 -80.00 80.00 -90.00 90.00 2000.00 -2000.00",
			"Expenses": "200.00 50.00 600.00 80.00 90.00",
			"Income":   "-2000.00",
			"Savings":  "-2000.00",
		}},
	}

	tab := regexp.MustCompile(`(?s)<button class="nav-link[^>]*>(.*?)</button>`)
	cell := regexp.MustCompile(`<td class="text-end">([^<]*)</td>`)
	for _, tc := range tests {
		for _, chart := range []string{"pie", "leaderboard", "bar", "radar"} {
			t.Run(tc.name+"/"+chart, func(t *testing.T) {
				reportConfigData = reportConfigStruct{Reports: []reportConfig{{
					Name: "test", Chart: chart, DateRange: "all time", DateFreq: "Monthly",
					Accounts: tc.accounts, CalculatedAccounts: tc.calc,
				}}}

				req := httptest.NewRequest("GET", "/report/test", http.NoBody)
				req.SetPathValue("reportName", "test")
				rec := httptest.NewRecorder()
				reportHandler(rec, req)
				if rec.Code != 200 {
					t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
				}

				names := tab.FindAllStringSubmatch(rec.Body.String(), -1)
				panes := strings.Split(rec.Body.String(), `<div class="tab-pane`)[1:]
				if len(names) != len(tc.want) || len(panes) != len(tc.want) {
					t.Fatalf("got %d tabs and %d tables, want %d", len(names), len(panes), len(tc.want))
				}
				for i, pane := range panes {
					name := html.UnescapeString(strings.TrimSpace(names[i][1]))
					var amounts []string
					for _, m := range cell.FindAllStringSubmatch(pane, -1) {
						amounts = append(amounts, m[1])
					}
					want, found := tc.want[name]
					if got := strings.Join(amounts, " "); !found || got != want {
						t.Errorf("%s: got %q, want %q", name, got, want)
					}
				}
			})
		}
	}
}

// The rows of a calculated account have to add up to its amount in the chart.
func TestCalculatedAccountRows(t *testing.T) {
	oldFile, oldConfig := ledgerFilePath, reportConfigData
	defer func() { ledgerFilePath, reportConfigData = oldFile, oldConfig }()

	ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
	journal := `2026/03/01 Garage
    Expenses:Car              200.00
    Assets:Bank

2026/03/02 Gas Station
    Expenses:Car:Fuel          50.00
    Assets:Bank

2026/03/03 Insurer
    Expenses:Car Insurance    600.00
    Assets:Bank

2026/03/04 Landlord
    Expenses:Rent             900.00
    Assets:Bank

2026/03/05 Client Visit
    Clients:Expenses:Car       70.00
    Assets:Bank
`
	if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		ops    []accountOp
		amount string
		rows   string // in the order of the file
	}{
		{"parent account", []accountOp{{Name: "Expenses", Operation: "+"}},
			"1750.00", "200.00 50.00 600.00 900.00"},
		{"added account", []accountOp{{Name: "Expenses:Car", Operation: "+"}},
			"250.00", "200.00 50.00"},
		{"subtracted account", []accountOp{{Name: "Expenses", Operation: "+"}, {Name: "Expenses:Car", Operation: "-"}},
			"1500.00", "600.00 900.00"},
		{"two added accounts", []accountOp{{Name: "Expenses:Car", Operation: "+"}, {Name: "Expenses:Car Insurance", Operation: "+"}},
			"850.00", "200.00 50.00 600.00"},
	}

	data := regexp.MustCompile(`(?s)label: "Calc".*?data: \[\s*"?([0-9.-]+)"?,?\s*\]`)
	cell := regexp.MustCompile(`<td class="text-end">([^<]*)</td>`)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reportConfigData = reportConfigStruct{Reports: []reportConfig{{
				Name: "test", Chart: "bar", DateRange: "all time", DateFreq: "Monthly",
				CalculatedAccounts: []calculatedAccount{{Name: "Calc", AccountOperations: tc.ops}},
			}}}

			req := httptest.NewRequest("GET", "/report/test", http.NoBody)
			req.SetPathValue("reportName", "test")
			rec := httptest.NewRecorder()
			reportHandler(rec, req)
			if rec.Code != 200 {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}

			amount := data.FindStringSubmatch(rec.Body.String())
			if amount == nil || amount[1] != tc.amount {
				t.Errorf("chart: got %q, want %q", amount, tc.amount)
			}

			// The first table is the "All" tab, the second the calculated account
			panes := strings.Split(rec.Body.String(), `<div class="tab-pane`)[1:]
			if len(panes) != 2 {
				t.Fatalf("got %d tables, want 2", len(panes))
			}
			var rows []string
			for _, m := range cell.FindAllStringSubmatch(panes[1], -1) {
				rows = append(rows, m[1])
			}
			if got := strings.Join(rows, " "); got != tc.rows {
				t.Errorf("rows: got %q, want %q", got, tc.rows)
			}
		})
	}
}
