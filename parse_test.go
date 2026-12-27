package ledger

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/howeyc/ledger/decimal"
)

type testCase struct {
	name         string
	data         string
	transactions []*Transaction
	err          error
}

var testCases = []testCase{
	{
		"simple",
		`1970/01/01 Payee
	Expense/test  (123 * 3)
	Assets
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(369.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-369.0),
					},
				},
			},
		},
		nil,
	},
	{
		"trailing space after amount",
		"1970/01/01 Payee\n\tExpense/test  40 \n\tAssets\n",
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(40.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-40.0),
					},
				},
			},
		},
		nil,
	},
	{
		"expression balances against its rounded amount",
		`1970/01/01 Payee
	Expense/test  (3 * 4.10)
	Assets  -12.30
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(12.30),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-12.30),
					},
				},
			},
		},
		nil,
	},
	{
		"bad payee line",
		`1970/01/01Payee
	Expense/test  (123 * 3)
	Assets      123
`,
		nil,
		errors.New(":1: unable to parse transaction: unable to parse payee line: 1970/01/01Payee"),
	},
	{
		"bad payee date",
		`1970/02/31 Payee
	Expense/test  (123 * 3)
	Assets      123
`,
		nil,
		errors.New(`:1: unable to parse transaction: unable to parse date(1970/02/31): parsing time "1970/02/31": extra text: "1970/02/31"`),
	},
	{
		"unbalanced error",
		`1970/01/01 Payee
	Expense/test  (123 * 3)
	Assets      123
`,
		nil,
		errors.New(":3: unable to parse transaction: unable to balance transaction: no empty account to place extra balance"),
	},
	{
		"single posting",
		`1970/01/01 Payee
	Assets:Account    5`,
		nil,
		errors.New(":2: unable to parse transaction: need at least two postings"),
	},
	{
		"no posting",
		`1970/01/01 Payee
`,
		nil,
		errors.New(":1: unable to parse transaction: need at least two postings"),
	},
	{
		"multiple empty",
		`1970/01/01 Payee
	Expense/test  (123 * 3)
	Wallet
	Assets      123
	Bank
`,
		nil,
		errors.New(":5: unable to parse transaction: unable to balance transaction: more than one account empty"),
	},
	{
		"all empty",
		`1970/01/01 Payee
	Expense/test
	Wallet
	Assets
	Bank
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name: "Expense/test",
					},
					{
						Name: "Wallet",
					},
					{
						Name: "Assets",
					},
					{
						Name: "Bank",
					},
				},
			},
		},
		nil,
	},
	{
		"multiple empty lines",
		`1970/01/01 Payee
	Expense/test  (123 * 3)
	Assets



1970/01/01 Payee
	Expense/test   123
	Assets
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(369.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-369.0),
					},
				},
			},
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-123.0),
					},
				},
			},
		},
		nil,
	},
	{
		"accounts with spaces",
		`1970/01/02 Payee
 Expense:test	369.0
 Assets

; Handle tabs between account and amount
; Also handle accounts with spaces
1970/01/01 Payee 5
	Expense:Cars R Us
	Expense:Cars  358.0
	Expense:Cranks	10
	Expense:Cranks Unlimited	10
	Expense:Cranks United  10
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC().AddDate(0, 0, 1),
				AccountChanges: []Account{
					{
						Name:    "Expense:test",
						Balance: decimal.NewFromFloat(369.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-369.0),
					},
				},
			},
			{
				Payee: "Payee 5",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense:Cars R Us",
						Balance: decimal.NewFromFloat(-388.0),
					},
					{
						Name:    "Expense:Cars",
						Balance: decimal.NewFromFloat(358.0),
					},
					{
						Name:    "Expense:Cranks",
						Balance: decimal.NewFromFloat(10.0),
					},
					{
						Name:    "Expense:Cranks Unlimited",
						Balance: decimal.NewFromFloat(10.0),
					},
					{
						Name:    "Expense:Cranks United",
						Balance: decimal.NewFromFloat(10.0),
					},
				},
				Comments: []string{
					"; Handle tabs between account and amount",
					"; Also handle accounts with spaces",
				},
			},
		},
		nil,
	},
	{
		"accounts with slashes",
		`1970-01-01 Payee
    Expense/another     5
	Expense/test
	Assets      -128
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/another",
						Balance: decimal.NewFromFloat(5.0),
					},
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-128.0),
					},
				},
			},
		},
		nil,
	},
	{
		"comment after payee",
		`; before trans
1970-01-01 Payee      ; payee comment
	Expense/test  123
	Assets
`,
		[]*Transaction{
			{
				Payee:        "Payee",
				Date:         time.Unix(0, 0).UTC(),
				PayeeComment: "; payee comment",
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-123.0),
					},
				},
				Comments: []string{
					"; before trans",
				},
			},
		},
		nil,
	},
	{
		"comment inside transaction",
		`1970-01-01 Payee
	Expense/test  123
	; Expense/test  123
	Assets
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-123.0),
					},
				},
				Comments: []string{
					"; Expense/test  123",
				},
			},
		},
		nil,
	},
	{
		"multiple comments",
		`; comment
	1970/01/01 Payee
	Expense/test   58
	Assets         -58           ; comment in trans
	Expense/unbalanced
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(58),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-58),
						Comment: "; comment in trans",
					},
					{
						Name:    "Expense/unbalanced",
						Balance: decimal.NewFromFloat(0),
					},
				},
				Comments: []string{
					"; comment",
				},
			},
		},
		nil,
	},
	{
		"empty account comment",
		`; comment
	1970/01/01 Payee
	Expense/test   58
	Assets                   ; comment in trans
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(58),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-58),
						Comment: "; comment in trans",
					},
				},
				Comments: []string{
					"; comment",
				},
			},
		},
		nil,
	},
	{
		"header comment",
		`; comment
	1970/01/01 Payee
	Expense/test   58
	Assets         -58
	Expense/test   158
	Assets         -158
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(58),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-58),
					},
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(158),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-158),
					},
				},
				Comments: []string{
					"; comment",
				},
			},
		},
		nil,
	},
	{
		"account skip",
		`1970/01/01 Payee
	Expense/test  123
	Assets

account Expense/test

account Assets
	note bambam
	payee junkjunk

1970/01/01 Payee
	Expense/test  (123 * 2)
	Assets
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-123.0),
					},
				},
			},
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(246.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-246.0),
					},
				},
			},
		},
		nil,
	},
	{
		"account skip ends at a whitespace-only line",
		"account Assets\n\tnote bambam\n \t \n1970/01/01 Payee\n\tExpense/test  123\n\tAssets\n",
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-123.0),
					},
				},
			},
		},
		nil,
	},
	{
		"multiple account skip",
		`1970/01/01 Payee
	Expense/test  123
	Assets

account Banking
account Expense/test
account Assets

1970/01/01 Payee
	Expense/test  (123 * 2)
	Assets
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-123.0),
					},
				},
			},
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(246.0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-246.0),
					},
				},
			},
		},
		nil,
	},
	{
		"zero before omitted amount",
		`1970/01/01 Payee
	Expense/test  123
	Expense/tip   0.00
	Assets
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123),
					},
					{
						Name:    "Expense/tip",
						Balance: decimal.NewFromFloat(0),
					},
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-123),
					},
				},
			},
		},
		nil,
	},
	{
		"omitted amount before zero",
		`1970/01/01 Payee
	Assets
	Expense/test  123
	Expense/tip   (5 - 5)
`,
		[]*Transaction{
			{
				Payee: "Payee",
				Date:  time.Unix(0, 0).UTC(),
				AccountChanges: []Account{
					{
						Name:    "Assets",
						Balance: decimal.NewFromFloat(-123),
					},
					{
						Name:    "Expense/test",
						Balance: decimal.NewFromFloat(123),
					},
					{
						Name:    "Expense/tip",
						Balance: decimal.NewFromFloat(0),
					},
				},
			},
		},
		nil,
	},
	{
		"unbalanced in cents with omitted amount",
		`2024/01/05 Dinner
	Expenses:Dining  (100/3)
	Owed:Ann         (100/3)
	Owed:Ben         (100/3)
	Assets:Cash
`,
		nil,
		errors.New(":5: unable to parse transaction: unable to balance transaction: amounts rounded to two decimals add up to -0.01, not zero"),
	},
	{
		"unbalanced in cents",
		`1970/01/01 Payee
	Fund A  10.125
	Fund B  10.125
	Cash    -20.25
`,
		nil,
		errors.New(":4: unable to parse transaction: unable to balance transaction: amounts rounded to two decimals add up to -0.01, not zero"),
	},
	{
		"zero without omitted amount",
		`1970/01/01 Payee
	Expense/test  123
	Assets        0
`,
		nil,
		errors.New(":3: unable to parse transaction: unable to balance transaction: no empty account to place extra balance"),
	},
}

func TestParseLedger(t *testing.T) {
	for _, tc := range testCases {
		b := bytes.NewBufferString(tc.data)
		transactions, err := ParseLedger(b)
		if (err != nil && tc.err == nil) || (err != nil && tc.err != nil && err.Error() != tc.err.Error()) {
			t.Errorf("Error: expected `%s`, got `%s`", tc.err, err)
		}
		exp, _ := json.Marshal(tc.transactions)
		got, _ := json.Marshal(transactions)
		if string(exp) != string(got) {
			t.Errorf("Error(%s): expected \n`%s`, \ngot \n`%s`", tc.name, exp, got)
		}
	}
}

func TestParseLedgerManyPostings(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		transactions, postings int
	}{
		{"buffer ends within a transaction", preAllocSize*3/45 + 2, 45},
		{"transaction larger than the buffer", 1, preAllocSize*6 + 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sb strings.Builder
			for range tc.transactions {
				sb.WriteString("1970/01/01 Payee\n")
				for range tc.postings - 1 {
					sb.WriteString("\tExpenses  1\n")
				}
				sb.WriteString("\tAssets\n\n")
			}

			transactions, err := ParseLedger(strings.NewReader(sb.String()))
			if err != nil {
				t.Fatal(err)
			}
			if len(transactions) != tc.transactions {
				t.Fatalf("expected %d transactions, got %d", tc.transactions, len(transactions))
			}
			for i, trans := range transactions {
				if len(trans.AccountChanges) != tc.postings {
					t.Fatalf("transaction %d: expected %d postings, got %d", i, tc.postings, len(trans.AccountChanges))
				}
				for j, acc := range trans.AccountChanges[:tc.postings-1] {
					if acc.Name != "Expenses" || acc.Balance != decimal.One {
						t.Fatalf("transaction %d: posting %d is %+v", i, j, acc)
					}
				}
				last := trans.AccountChanges[tc.postings-1]
				if want := decimal.NewFromInt(int64(1 - tc.postings)); last.Name != "Assets" || last.Balance != want {
					t.Fatalf("transaction %d: last posting is %+v", i, last)
				}
			}
    	})
	}
}

func TestParseLedgerReadError(t *testing.T) {
	const journal = "1970/01/01 Payee\n\tExpenses  1\n\tAssets\n\n"

	for _, tc := range []struct {
		name   string
		reader io.Reader
		err    string
	}{
		{"line too long", strings.NewReader(journal + "; " + strings.Repeat("x", bufio.MaxScanTokenSize) + "\n" + journal),
			":5: unable to read ledger: bufio.Scanner: token too long"},
		{"reader fails", io.MultiReader(strings.NewReader(journal), iotest.ErrReader(errors.New("disk on fire"))),
			":5: unable to read ledger: disk on fire"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseLedger(tc.reader)
			if err == nil || err.Error() != tc.err {
				t.Errorf("expected error %q, got %v", tc.err, err)
			}
		})
	}
}

func TestParseLedgerAsync(t *testing.T) {
	buf := bytes.NewBufferString(`; test
account bam:bam
	subacc line  ; sub comment
	another subacc line

1970/01/01 Payee
	Assets       50
	Expenses

1970/02/30 Error  ; oops
	Assets   30
	Expenses

1970/01/01bbafafdaf;bad comment
	Assets 20
	Expenses

account endofledger`)

	tc, ec := ParseLedgerAsync(buf)

	var trans []*Transaction
	var errors []error

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		for t := range tc {
			trans = append(trans, t)
		}
		wg.Done()
	}()
	go func() {
		for e := range ec {
			errors = append(errors, e)
		}
		wg.Done()
	}()
	wg.Wait()

	if len(trans) < 1 || len(errors) < 1 {
		t.Error("async parse failed")
	}
}

func TestParseLedgerAsyncBalanceAfterError(t *testing.T) {
	tc, ec := ParseLedgerAsync(bytes.NewBufferString(`1970/01/01 Unbalanced
	Expenses     10
	Assets       -5 ; comment

1970/01/02 Payee
	Expenses     3
	Assets
`))

	var errors []error
	done := make(chan struct{})
	go func() {
		for e := range ec {
			if e != nil {
				errors = append(errors, e)
			}
		}
		close(done)
	}()

	var trans []*Transaction
	for t := range tc {
		trans = append(trans, t)
	}
	<-done

	if len(errors) != 1 {
		t.Errorf("expected only the first transaction to fail, got %v", errors)
	}
	if len(trans) != 1 {
		t.Fatalf("expected 1 transaction, got %d", len(trans))
	}
	if got := trans[0].AccountChanges[1].Comment; got != "" {
		t.Errorf("expected no comment, got %s", got)
	}
	if got := trans[0].AccountChanges[1].Balance; got.Cmp(decimal.NewFromInt(-3)) != 0 {
		t.Errorf("expected -3.00, got %s", got.StringFixedBank())
	}
}

func TestParseLedgerAmountExpression(t *testing.T) {
	tests := []struct {
		posting string
		name    string
		balance string
		err     string
	}{
		{"Expenses:Food  (2 * (3 + 4))", "Expenses:Food", "14.00", ""},
		{"Expenses:Food  (100/3) ; split", "Expenses:Food", "33.33", ""},
		{"Expenses:Food  (5 - 5)", "Expenses:Food", "0.00", ""},
		{"Expenses:Food (weekly)", "Expenses:Food (weekly)", "-7.00", ""},
		{"Expenses:Food (weekly)  5", "Expenses:Food (weekly)", "5.00", ""},
		{"Expenses:Food (", "Expenses:Food (", "-7.00", ""},
		{"Expenses:Food  (5 +)", "", "", `unable to evaluate amount "(5 +)"`},
		{"Expenses:Food  (2x3)", "", "", `unable to evaluate amount "(2x3)"`},
		{"Expenses:Food  (1 + 2) USD", "", "", `unable to evaluate amount "(1 + 2) USD"`},
		{"Expenses:Food  (5 / 0)", "", "", `unable to evaluate amount "(5 / 0)": result out of range`},
		{"Expenses:Food  (0 / 0)", "", "", `unable to evaluate amount "(0 / 0)": result out of range`},
		{"Expenses:Food  (10 ^ 16)", "", "", `unable to evaluate amount "(10 ^ 16)": result out of range`},
	}
	for _, tc := range tests {
		t.Run(tc.posting, func(t *testing.T) {
			other := "Assets:Cash"
			if tc.balance == "-7.00" {
				other = "Assets:Cash  7"
			}
			trans, err := ParseLedger(strings.NewReader("1970/01/01 Payee\n\t" + tc.posting + "\n\t" + other + "\n"))
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("expected error with %q, got %v", tc.err, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := trans[0].AccountChanges[0]
			if got.Name != tc.name || got.Balance.StringFixedBank() != tc.balance {
				t.Errorf("expected %q %s, got %q %s", tc.name, tc.balance, got.Name, got.Balance.StringFixedBank())
			}
		})
	}
}

func TestParseLedgerAsyncAfterExpressionError(t *testing.T) {
	tc, ec := ParseLedgerAsync(strings.NewReader("1970/01/01 A\n\tExpenses  (5 +)\n\tAssets\n\n1970/01/02 B\n\tExpenses  3\n\tAssets\n"))

	var errs []error
	done := make(chan struct{})
	go func() {
		for e := range ec {
			if e != nil {
				errs = append(errs, e)
			}
		}
		close(done)
	}()
	var trans []*Transaction
	for tr := range tc {
		trans = append(trans, tr)
	}
	<-done

	if len(errs) != 1 || len(trans) != 1 || trans[0].Payee != "B" {
		t.Errorf("expected one error and the second transaction, got %v and %v", errs, trans)
	}
}

func BenchmarkParseLedger(b *testing.B) {
	for b.Loop() {
		_, _ = ParseLedgerFile("testdata/ledgerBench.dat")
	}
}
