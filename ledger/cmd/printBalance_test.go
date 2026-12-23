package cmd

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/howeyc/ledger/decimal"
	"github.com/howeyc/ledger/ledger/cmd/internal/fastcolor"
)

func TestFormatChange(t *testing.T) {
	tests := []struct {
		name              string
		previous, current float64
		want              string
	}{
		{"fall", 410.51, 310, "(-24.5%)"}, // -100.51 / 410.51
		{"growth", 310, 350, "(+12.9%)"},  // 40 / 310
		{"no change", 310, 310, "(+0.0%)"},
		{"tiny fall", 10000, 9999, "(+0.0%)"}, // -0.01%, no negative zero
		{"income grows", -4000, -5000, "(+25.0%)"},
		{"income falls", -5000, -4500, "(-10.0%)"},
		{"down to zero", 200, 0, "(-100.0%)"},
		{"income down to zero", -200, 0, "(-100.0%)"},
		{"from zero", 0, 200, ""},
		{"zero to zero", 0, 0, ""},
		{"positive to negative", 100, -50, ""},
		{"negative to positive", -100, 50, ""},
		{"widest", 1, 100.99, "(+9999.0%)"},
		{"too wide", 1, 101, "(>+9999%)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatChange(decimal.NewFromFloat(tc.previous), decimal.NewFromFloat(tc.current))
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// balanceOutput runs the balance command by month, 50 columns wide, and returns what it prints.
func balanceOutput(t *testing.T, journal string, change bool, args ...string) string {
	t.Helper()

	oldFile, oldPeriod, oldChange := ledgerFilePath, period, showChange
	oldColumns, oldDepth, oldNoColor, oldStdout := columnWidth, transactionDepth, fastcolor.NoColor, os.Stdout
	defer func() {
		ledgerFilePath, period, showChange = oldFile, oldPeriod, oldChange
		columnWidth, transactionDepth, fastcolor.NoColor, os.Stdout = oldColumns, oldDepth, oldNoColor, oldStdout
	}()

	ledgerFilePath = filepath.Join(t.TempDir(), "test.ledger")
	if err := os.WriteFile(ledgerFilePath, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()

	period, showChange, columnWidth, transactionDepth = "Monthly", change, 50, -1
	fastcolor.NoColor, os.Stdout = true, out
	balanceCmd.Run(balanceCmd, args)

	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

// No transactions in April, so May has no previous period to compare with.
const changeJournal = `2020/01/05 January
    Expenses:Fuel    410.51
    Income:Salary  -4000.00
    Assets:Bank

2020/02/05 February
    Expenses:Food    100.00
    Expenses:Fuel    310.00
    Income:Salary  -5000.00
    Assets:Bank

2020/03/05 March
    Expenses:Fuel    350.00
    Income:Salary  -4500.00
    Assets:Bank

2020/05/05 May
    Expenses:Fuel    100.00
    Assets:Bank
`

func TestBalanceChange(t *testing.T) {
	// Expenses: 410.51, 410.00 (-0.12%), 350.00 (-60/410)
	// Total: -3589.49, -4590.00 (1000.51/3589.49), -4150.00 (-440/4590)
	want := `2020/01/01 - 2020/01/31
==================================================
Expenses                         410.51
Expenses:Fuel                    410.51
Income                         -4000.00
Income:Salary                  -4000.00
--------------------------------------------------
                               -3589.49

==================================================
2020/02/01 - 2020/02/29
==================================================
Expenses                         410.00    (-0.1%)
Expenses:Food                    100.00
Expenses:Fuel                    310.00   (-24.5%)
Income                         -5000.00   (+25.0%)
Income:Salary                  -5000.00   (+25.0%)
--------------------------------------------------
                               -4590.00   (+27.9%)

==================================================
2020/03/01 - 2020/03/31
==================================================
Expenses                         350.00   (-14.6%)
Expenses:Fuel                    350.00   (+12.9%)
Income                         -4500.00   (-10.0%)
Income:Salary                  -4500.00   (-10.0%)
--------------------------------------------------
                               -4150.00    (-9.6%)

==================================================
2020/05/01 - 2020/05/31
==================================================
Expenses                         100.00
Expenses:Fuel                    100.00
--------------------------------------------------
                                 100.00
`
	if got := balanceOutput(t, changeJournal, true, "Expenses", "Income"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestBalancePeriodWithoutChange(t *testing.T) {
	want := `2020/01/01 - 2020/01/31
==================================================
Expenses                                    410.51
Expenses:Fuel                               410.51
--------------------------------------------------
                                            410.51

==================================================
2020/02/01 - 2020/02/29
==================================================
Expenses                                    310.00
Expenses:Fuel                               310.00
--------------------------------------------------
                                            310.00

==================================================
2020/03/01 - 2020/03/31
==================================================
Expenses                                    350.00
Expenses:Fuel                               350.00
--------------------------------------------------
                                            350.00

==================================================
2020/05/01 - 2020/05/31
==================================================
Expenses                                    100.00
Expenses:Fuel                               100.00
--------------------------------------------------
                                            100.00
`
	if got := balanceOutput(t, changeJournal, false, "Fuel"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
