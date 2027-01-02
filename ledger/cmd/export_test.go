package cmd

import (
	"strings"
	"testing"

	"github.com/howeyc/ledger"
)

func TestPrintBeancount(t *testing.T) {
	const journal = `2024/01/05 Joe "The Plumber" Smith
    Assets:Bank     -10.00
    Expenses:Home    10.00

2024/01/06 C:\
    Assets:Cash     -5.00
    Expenses:Food    5.00
`
	plumber := `2024-01-05 * "Joe \"The Plumber\" Smith" ` + "\n" +
		"    Assets:Bank          -10.00 USD \n" +
		"    Expenses:Home          10.00 USD \n\n"
	backslash := `2024-01-06 * "C:\\" ` + "\n" +
		"    Assets:Cash          -5.00 USD \n" +
		"    Expenses:Food          5.00 USD \n\n"

	tests := []struct {
		name   string
		filter []string
		want   string
	}{
		{
			"no filter", nil,
			"2024-01-03 open Assets:Bank\n" +
				"2024-01-03 open Assets:Cash\n" +
				"2024-01-03 open Expenses:Food\n" +
				"2024-01-03 open Expenses:Home\n" +
				plumber + backslash,
		},
		{
			"account filter", []string{"Food"},
			"2024-01-03 open Assets:Cash\n" +
				"2024-01-03 open Expenses:Food\n" +
				backslash,
		},
		{"filter without matches", []string{"Income"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			trans, err := ledger.ParseLedger(strings.NewReader(journal))
			if err != nil {
				t.Fatal(err)
			}
			got := printed(t, func([]*ledger.Transaction) { PrintBeancount(trans, tt.filter) })
			if got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}
