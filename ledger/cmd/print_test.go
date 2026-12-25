package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/howeyc/ledger"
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

// The output of print and equity has to be a valid ledger file with the same amounts.
func TestWriteTransactionKeepsAmounts(t *testing.T) {
	trans, err := ledger.ParseLedger(strings.NewReader("2024/01/05 Dinner\n" +
		"    Expenses:Dining    (100/3)\n" +
		"    Owed:Ann           (100/3)\n" +
		"    Owed:Ben           0.007\n" +
		"    Assets:Cash\n"))
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	WriteTransaction(&out, trans[0], 30)

	want := "2024/01/05 Dinner\n" +
		"    Assets:Cash        -66.673\n" +
		"    Expenses:Dining     33.333\n" +
		"    Owed:Ann            33.333\n" +
		"    Owed:Ben             0.007\n\n"
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
	if _, err := ledger.ParseLedger(strings.NewReader(out.String())); err != nil {
		t.Errorf("unable to read the output: %v", err)
	}
}
