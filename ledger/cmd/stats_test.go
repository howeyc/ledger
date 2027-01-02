package cmd

import (
	"strings"
	"testing"

	"github.com/howeyc/ledger"
)

func TestPrintStatsPerDay(t *testing.T) {
	tests := []struct {
		name  string
		dates []string
		want  []string
	}{
		{"one transaction", []string{"2024/01/05"}, []string{"1 (1.0 per day)", "2 (2.0 per day)"}},
		{"same day", []string{"2024/01/05", "2024/01/05"}, []string{"2 (2.0 per day)", "4 (4.0 per day)"}},
		{"next day", []string{"2024/01/05", "2024/01/06"}, []string{"2 (2.0 per day)", "4 (4.0 per day)"}},
		{"four days later", []string{"2024/01/05", "2024/01/09"}, []string{"2 (0.5 per day)", "4 (1.0 per day)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var journal strings.Builder
			for _, date := range tt.dates {
				journal.WriteString(date + " Store\n    Assets:Bank     -10.00\n    Expenses:Food    10.00\n\n")
			}
			trans, err := ledger.ParseLedger(strings.NewReader(journal.String()))
			if err != nil {
				t.Fatal(err)
			}

			got := printed(t, func([]*ledger.Transaction) { printStats(trans) })
			for i, label := range []string{"Number of transactions    : ", "Number of postings        : "} {
				if want := label + tt.want[i] + "\n"; !strings.Contains(got, want) {
					t.Errorf("got:\n%s\nwant line:\n%s", got, want)
				}
			}
		})
	}
}
