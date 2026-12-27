package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/howeyc/ledger"
)

func TestAddTransactionAfterLastPosting(t *testing.T) {
	ledgerFile := filepath.Join(t.TempDir(), "test.ledger")
	journal := "2026/03/01 Rent\n    Expenses:Rent    500.00\n    Assets:Bank\n"
	if err := os.WriteFile(ledgerFile, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}

	oldFile := ledgerFilePath
	defer func() { ledgerFilePath = oldFile }()
	ledgerFilePath = ledgerFile

	form := url.Values{
		"transactionDate":     {"2026-03-05"},
		"transactionPayee":    {"Groceries"},
		"transactionAccount1": {"Expenses:Food"},
		"transactionAmount1":  {"42.10"},
		"transactionAccount2": {"Assets:Bank"},
	}
	req := httptest.NewRequest("POST", "/addtrans", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	addTransactionPostHandler(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}

	trans, err := ledger.ParseLedgerFile(ledgerFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(trans) != 2 {
		t.Fatalf("got %d transactions, want 2", len(trans))
	}
}

func TestAddTransactionInCents(t *testing.T) {
	const journal = "2026/03/01 Rent\n    Expenses:Rent    500.00\n    Assets:Bank\n\n"
	const refused = "no empty account to place extra balance"

	oldFile := ledgerFilePath
	defer func() { ledgerFilePath = oldFile }()

	for _, tc := range []struct {
		name string
		form []string // account and amount in turn
		want string   // postings as written, sorted by account
		err  string
	}{
		{
			// 100/3 is 33.333, and 33.33 + 33.33 = 66.66
			name: "rest goes to the empty account",
			form: []string{"Expenses:Dining", "(100/3)", "Owed:Ann", "(100/3)", "Visa", ""},
			want: "Expenses:Dining 33.33\nOwed:Ann 33.33\nVisa -66.66\n",
		},
		{
			name: "negative amounts",
			form: []string{"Visa", "", "Income:A", "-33.333", "Income:B", "-33.333"},
			want: "Income:A -33.33\nIncome:B -33.33\nVisa 66.66\n",
		},
		{
			// 10.03 + 0.02 = 10.05, but the exact sum 10.045 is rounded to 10.04
			name: "rest of the rounded amounts",
			form: []string{"Dining", "10.027", "Tips", "0.018", "Visa", ""},
			want: "Dining 10.03\nTips 0.02\nVisa -10.05\n",
		},
		{
			name: "same account with and without an amount",
			form: []string{"Bank", "10.125", "Bank", "10.125", "Bank", ""},
			want: "Bank 10.12\nBank 10.12\nBank -20.24\n",
		},
		{
			name: "comments",
			form: []string{"Dining", "(100/3) ; me", "Owed:Ann", "(100/3) ; Ann", "Visa", "; card"},
			want: "Dining 33.33 ; me\nOwed:Ann 33.33 ; Ann\nVisa -66.66 ; card\n",
		},
		{
			// A zero is an amount, not an empty account
			name: "zero as amount",
			form: []string{"Dining", "(100/3)", "Owed:Ann", "(100/3)", "Visa", "0"},
			err:  "no empty account to place extra balance",
		},
		{
			name: "one amount with a third decimal",
			form: []string{"Dining", "10.125", "Visa", ""},
			want: "Dining 10.12\nVisa -10.12\n",
		},
		{
			name: "below half a cent",
			form: []string{"Fees", "0.004", "Fees:Other", "0.004", "Visa", ""},
			want: "Fees 0.00\nFees:Other 0.00\nVisa 0.00\n",
		},
		{
			// 10.12 + 10.12 - 20.25 = -0.01
			name: "empty account although the amounts balance",
			form: []string{"Fund A", "10.125", "Fund B", "10.125", "Cash", "-20.25", "Fees", ""},
			want: "Cash -20.25\nFees 0.01\nFund A 10.12\nFund B 10.12\n",
		},
		{
			name: "three equal shares",
			form: []string{"Dining", "(100/3)", "Owed:Ann", "(100/3)", "Owed:Ben", "(100/3)", "Visa", ""},
			want: "Dining 33.33\nOwed:Ann 33.33\nOwed:Ben 33.33\nVisa -99.99\n",
		},
		{
			name: "all filled in and equal in cents",
			form: []string{"Fund A", "10.126", "Cash", "-10.126"},
			want: "Cash -10.13\nFund A 10.13\n",
		},
		{
			name: "all filled in",
			form: []string{"Fund A", "10.125", "Fund B", "10.125", "Cash", "-20.25"},
			err:  refused,
		},
		{
			// 10.00 + 0.00 - 10.01
			name: "all filled in with an amount below half a cent",
			form: []string{"Fund A", "10.004", "Fees", "0.003", "Cash", "-10.007"},
			err:  refused,
		},
		{
			name: "two empty accounts",
			form: []string{"Fund A", "10.125", "Fund B", "10.125", "Cash", "-20.25", "Fees", "", "Tax", ""},
			err:  "more than one account empty",
		},
		{
			// Written as "4.00 ; a", which is read as an account
			name: "amounts without an account",
			form: []string{"", "(2 + 2) ; a", "", "(2 + 2) ; b", "Cash", ""},
			err:  "more than one account empty",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
			if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
				t.Fatal(err)
			}

			form := url.Values{"transactionDate": {"2026-03-05"}, "transactionPayee": {"Dinner"}}
			for i := 0; i < len(tc.form); i += 2 {
				form.Set(fmt.Sprintf("transactionAccount%d", i/2+1), tc.form[i])
				form.Set(fmt.Sprintf("transactionAmount%d", i/2+1), tc.form[i+1])
			}
			req := httptest.NewRequest("POST", "/addtrans", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			addTransactionPostHandler(rec, req)

			written, err := os.ReadFile(ledgerFilePath)
			if err != nil {
				t.Fatal(err)
			}
			if tc.err != "" {
				if rec.Code != 500 || !strings.Contains(rec.Body.String(), tc.err) {
					t.Errorf("status %d: %s", rec.Code, rec.Body.String())
				}
				if string(written) != journal {
					t.Errorf("file changed:\n%s", written)
				}
				return
			}

			if rec.Code != 200 {
				t.Errorf("status %d: %s", rec.Code, rec.Body.String())
			}
			added, ok := strings.CutPrefix(string(written), journal+"2026/03/05 Dinner\n")
			if !ok {
				t.Fatalf("got:\n%s", written)
			}
			var got strings.Builder
			for line := range strings.Lines(strings.TrimSuffix(added, "\n")) {
				got.WriteString(strings.Join(strings.Fields(line), " ") + "\n")
			}
			if got.String() != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got.String(), tc.want)
			}
		})
	}
}

// The accounts page links to the account page, so what is listed there has to add up to the balance of the link.
func TestAccountPageListsOwnPostings(t *testing.T) {
	oldFile := ledgerFilePath
	defer func() { ledgerFilePath = oldFile }()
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
`
	if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}

	cell := regexp.MustCompile(`<td class="text-end">([^<]*)</td>`)
	for _, tc := range []struct {
		account string
		want    string // amounts in the order of the file
	}{
		{"Expenses:Car", "200.00 50.00"}, // 250.00 on the accounts page
		{"Expenses:Car:Fuel", "50.00"},
		{"Expenses:Car Insurance", "600.00"},
		{"Expenses", "200.00 50.00 600.00"},
		{"Clients", "70.00"},
		{"Clients:Expenses:Car", "70.00"},
		{"Assets:Bank", "-200.00 -50.00 -600.00 -70.00"},
	} {
		t.Run(tc.account, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/account/name", http.NoBody)
			req.SetPathValue("accountName", tc.account)
			rec := httptest.NewRecorder()
			accountHandler(rec, req)
			if rec.Code != 200 {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}

			var amounts []string
			for _, m := range cell.FindAllStringSubmatch(rec.Body.String(), -1) {
				amounts = append(amounts, m[1])
			}
			if got := strings.Join(amounts, " "); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
