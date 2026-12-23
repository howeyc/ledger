package cmd

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/howeyc/ledger"
	"github.com/howeyc/ledger/ledger/cmd/internal/fastcolor"
)

// Assets:Bank and Assets:Loan cancel out, so Assets is zero.
const largeAmountJournal = `2024/01/05 Sale
    Assets:Bank      123456789.00
    Assets:Loan     -123456789.00
    Expenses:Fees         10.00
    Income:Sales         -10.00
`

// Each amount is up to 11 characters, the running totals are longer.
const largeRunningJournal = `2024/01/05 Sale
    Assets:Bank      9999999.00
    Income:Sales    -9999999.00

2024/01/06 Sale
    Assets:Bank      9999999.00
    Income:Sales    -9999999.00
`

// reportOutput returns what report writes to standard output for the journal.
func reportOutput(t *testing.T, journal string, color bool, report func(trans []*ledger.Transaction)) string {
	t.Helper()

	trans, err := ledger.ParseLedger(strings.NewReader(journal))
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()

	defer func(noColor bool, stdout *os.File) {
		fastcolor.NoColor, os.Stdout = noColor, stdout
	}(fastcolor.NoColor, os.Stdout)
	fastcolor.NoColor, os.Stdout = !color, out
	report(trans)

	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

var colorCodes = regexp.MustCompile("\x1b\\[[0-9]+m")

func TestLargeAmounts(t *testing.T) {
	balances := func(filter []string, depth, columns int) func([]*ledger.Transaction) {
		return func(trans []*ledger.Transaction) {
			PrintBalances(ledger.GetBalances(trans, filter), false, depth, columns)
		}
	}
	register := func(filter []string, columns int) func([]*ledger.Transaction) {
		return func(trans []*ledger.Transaction) {
			PrintRegister(trans, filter, columns)
		}
	}

	tests := []struct {
		name, journal string
		report        func([]*ledger.Transaction)
		want          string
	}{
		{
			// 13 for the amount, so 26 are left for the name
			"balance", largeAmountJournal, balances(nil, -1, 40),
			"Assets:Bank                 123456789.00\n" +
				"Assets:Loan                -123456789.00\n" +
				"Expenses                           10.00\n" +
				"Expenses:Fees                      10.00\n" +
				"Income                            -10.00\n" +
				"Income:Sales                      -10.00\n" +
				"----------------------------------------\n" +
				"                                    0.00\n",
		},
		{
			"balance, only the total is large", largeRunningJournal, balances([]string{"Income"}, 0, 20),
			"--------------------\n" +
				"        -19999998.00\n",
		},
		{
			// raised to 15 columns, as the name needs at least one
			"balance, columns too small", largeAmountJournal, balances([]string{"Loan"}, 2, 12),
			"A -123456789.00\n" +
				"A -123456789.00\n" +
				"---------------\n" +
				"  -123456789.00\n",
		},
		{
			// the large amounts are below the depth, so names keep 11 of 22
			"balance, large amounts not shown", largeAmountJournal, balances(nil, 1, 22),
			"Expenses         10.00\n" +
				"Income          -10.00\n" +
				"----------------------\n" +
				"                  0.00\n",
		},
		{
			// 10 for the amount and 11 for the total leave 8 for the payee and 17 for the account
			"register, only the running total is large", largeRunningJournal, register([]string{"Assets"}, 60),
			"2024/01/05 Sale     Assets:Bank       9999999.00  9999999.00\n" +
				"2024/01/06 Sale     Assets:Bank       9999999.00 19999998.00\n",
		},
		{
			// 13 for the amount and 12 for the total leave 7 for the payee and 14 for the account
			"register, amount larger than the total", largeAmountJournal, register(nil, 60),
			"2024/01/05 Sale    Assets:Bank     123456789.00 123456789.00\n" +
				"2024/01/05 Sale    Assets:Loan    -123456789.00         0.00\n" +
				"2024/01/05 Sale    Expenses:Fees          10.00        10.00\n" +
				"2024/01/05 Sale    Income:Sales          -10.00         0.00\n",
		},
		{
			// raised to 38 columns: 10 + 11 + 12, 4 spaces and 1 for the account
			"register, columns too small", largeRunningJournal, register([]string{"Income"}, 35),
			"2024/01/05  I -9999999.00  -9999999.00\n" +
				"2024/01/06  I -9999999.00 -19999998.00\n",
		},
		{
			"register, large amounts filtered out", largeAmountJournal, register([]string{"Fees"}, 49),
			"2024/01/05 Sale  Expenses:F      10.00      10.00\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reportOutput(t, tt.journal, false, tt.report); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
			got := colorCodes.ReplaceAllString(reportOutput(t, tt.journal, true, tt.report), "")
			if got != tt.want {
				t.Errorf("with color, got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

func TestLargeAmountsChange(t *testing.T) {
	const journal = `2024/01/05 January
    Assets:Bank      100000000.00
    Income:Sales

2024/02/05 February
    Assets:Bank      150000000.00
    Income:Sales
`
	// 13 for the amount and 11 for the change, so 25 of 50 are left for the name
	want := "Assets                     150000000.00   (+50.0%)\n" +
		"Assets:Bank                150000000.00   (+50.0%)\n" +
		"Income                    -150000000.00   (+50.0%)\n" +
		"Income:Sales              -150000000.00   (+50.0%)\n"
	if got := balanceOutput(t, journal, true); !strings.Contains(got, want) {
		t.Errorf("got:\n%s\nwant it to contain:\n%s", got, want)
	}
}
