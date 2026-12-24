package cmd

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/howeyc/ledger"
	"github.com/howeyc/ledger/decimal"
	"github.com/howeyc/ledger/ledger/cmd/internal/fastcolor"
)

const columnsJournal = `2024/01/05 Café
    Assets:Bank     -10.00
    Expenses:Food    10.00
`

// printed returns what print writes to standard output for columnsJournal, without color.
func printed(t *testing.T, print func(trans []*ledger.Transaction)) string {
	t.Helper()

	trans, err := ledger.ParseLedger(strings.NewReader(columnsJournal))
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
	fastcolor.NoColor, os.Stdout = true, out
	print(trans)

	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestPrintBalancesWide(t *testing.T) {
	sp := func(n int) string { return strings.Repeat(" ", n) }

	// 200 columns: 189 for the name, a space, 10 for the balance.
	want := "Assets" + sp(183) + "     -10.00\n" +
		"Assets:Bank" + sp(178) + "     -10.00\n" +
		"Expenses" + sp(181) + "      10.00\n" +
		"Expenses:Food" + sp(176) + "      10.00\n" +
		strings.Repeat("-", 200) + "\n" +
		sp(189) + "       0.00\n"
	got := printed(t, func(trans []*ledger.Transaction) {
		PrintBalances(ledger.GetBalances(trans, nil), false, -1, 200)
	})
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPrintRegisterWide(t *testing.T) {
	sp := func(n int) string { return strings.Repeat(" ", n) }

	// 634 columns: 34 for the date, amounts and spaces, 200 for the payee, 400 for the account.
	want := "2024/01/05 Café" + sp(196) + " Assets:Bank" + sp(389) + "     -10.00     -10.00\n" +
		"2024/01/05 Café" + sp(196) + " Expenses:Food" + sp(387) + "      10.00       0.00\n"
	got := printed(t, func(trans []*ledger.Transaction) {
		PrintRegister(trans, nil, 634)
	})
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPrintLedgerNarrow(t *testing.T) {
	want := "2024/01/05 Café\n" +
		"    Assets:Bank -10.00\n" +
		"    Expenses:Food 10.00\n\n"
	for _, columns := range []int{0, 3, 4} {
		spaceStr = ""
		got := printed(t, func(trans []*ledger.Transaction) {
			PrintLedger(trans, nil, columns)
		})
		if got != want {
			t.Errorf("columns %d: got:\n%s\nwant:\n%s", columns, got, want)
		}
	}
}

func TestPrintLedgerThreeDecimals(t *testing.T) {
	// 100/3 is 33.333, so 100 - 33.333 - 33.333 = 33.334 is left for the third.
	// 10.125 + 10.125 = 20.25
	const journal = `2026/01/05 Dinner
    Assets:Owed:Ann    (100/3) ; Ann
    Assets:Owed:Bob    (100/3)
    Expenses:Dining
    Liabilities:Visa   -100

2026/01/06 Fund buy
    Assets:Fund A      10.125
    Assets:Fund B      10.125
    Assets:Cash        -20.25

2026/01/07 Fee
    Expenses:Fees      0.0059
    Assets:Cash
`
	want := "2026/01/05 Dinner\n" +
		"    Assets:Owed:Ann   33.333 ; Ann\n" +
		"    Assets:Owed:Bob   33.333\n" +
		"    Expenses:Dining   33.334\n" +
		"    Liabilities:Visa -100.00\n\n" +
		"2026/01/06 Fund buy\n" +
		"    Assets:Cash       -20.25\n" +
		"    Assets:Fund A     10.125\n" +
		"    Assets:Fund B     10.125\n\n" +
		"2026/01/07 Fee\n" +
		"    Assets:Cash       -0.005\n" +
		"    Expenses:Fees      0.005\n\n"
	printLedger := func(trans []*ledger.Transaction) { PrintLedger(trans, nil, 28) }
	got := reportOutput(t, journal, false, printLedger)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := reportOutput(t, got, false, printLedger); again != want {
		t.Errorf("printed again, got:\n%s\nwant:\n%s", again, want)
	}
}

func TestWriteTransactionReadBack(t *testing.T) {
	files, err := filepath.Glob("../../testdata/*.dat")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, "../book/src/ledger.dat")
	read := 0
	for _, file := range files {
		trans, err := ledger.ParseLedgerFile(file)
		if err != nil {
			continue // broken on purpose
		}
		read++
		// As in the file, and with amounts that need the third decimal
		for _, third := range []decimal.Decimal{0, 3} {
			for _, tr := range trans {
				tr.AccountChanges[0].Balance += third
				tr.AccountChanges[1].Balance -= third
			}
			var sb strings.Builder
			for _, tr := range trans {
				WriteTransaction(&sb, tr, 80)
			}
			got, err := ledger.ParseLedger(strings.NewReader(sb.String()))
			if err != nil {
				t.Errorf("%s: %v", file, err)
				continue
			}
			if !reflect.DeepEqual(got, trans) {
				t.Errorf("%s: transactions differ after reading them back:\n%s", file, sb.String())
			}
		}
	}
	if read < 6 {
		t.Errorf("only %d of %d files could be read", read, len(files))
	}
}
