package cmd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/howeyc/ledger"
	"github.com/howeyc/ledger/decimal"
)

func Test_parseCSVAmount(t *testing.T) {
	// want is in thousandths
	valid := []struct {
		in   string
		want decimal.Decimal
	}{
		{"", 0},
		{"  ", 0},
		{"-", 0},
		{"0.00", 0},
		{"12", 12000},
		{"12.", 12000},
		{"-12.34", -12340},
		{".5", 500},
		{"-.5", -500},
		{"1.2349", 1234},
		{"1250.00", 1250000},
		{"+5.00", 5000},
		{" 12.34 ", 12340},
		{"1,250.00", 1250000},
		{"-1,250.00", -1250000},
		{"12,345,678.90", 12345678900},
		{"1,250,000", 1250000000},
		{"$899.99", 899990},
		{"$ 899.99", 899990},
		{"-$5.00", -5000},
		{"$-5.00", -5000},
		{"€1,250.00", 1250000},
		{"(45.00)", -45000},
		{"($1,045.00)", -1045000},
		{"$(45.00)", -45000},
		{"45.00-", -45000},
		{"45.000-", -45000},
	}
	for _, tt := range valid {
		if got, err := parseCSVAmount(tt.in); err != nil || got != tt.want {
			t.Errorf("parseCSVAmount(%q) = %d, %v, want %d", tt.in, got, err, tt.want)
		}
	}

	invalid := []string{
		// decimal comma, or can be one
		"1.250,00", "12,50", "1,250", "-1,250",
		// not groups of three
		"1,25.00", "1,2500.00", "1234,567.00", ",250.00", "1,250,00",
		// more than one sign, or half a pair
		"--5.00", "-5.00-", "(-5.00)", "-(5.00)", "+5.00-", "(5.00", "5.00)",
		// not only a number
		"n/a", ".", "$", "()", "1.2.3", "1.234.567", "12.345x", "5.00 CR", "1 250.00", "1e3",
		// too big
		"1234567890123456789",
	}
	for _, in := range invalid {
		if got, err := parseCSVAmount(in); err == nil {
			t.Errorf("parseCSVAmount(%q) = %d, want an error", in, got)
		}
	}
}

// Test_importCSVHelper is not a test, it is the process started by runImport.
func Test_importCSVHelper(t *testing.T) {
	if os.Getenv("LEDGER_TEST_IMPORT") == "" {
		t.Skip("only for runImport")
	}
	rootCmd.SetArgs(strings.Split(os.Getenv("LEDGER_TEST_IMPORT"), "\n"))
	Execute()
	os.Exit(0)
}

const importJournal = `2026/01/01 Opening
    Assets:Bank:Checking    1280.00
    Equity:Opening
`

// runImport runs the import command in its own process, as it can exit.
func runImport(t *testing.T, csvData string, flags ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	return runImportFile(t, "bank.csv", csvData, flags...)
}

// runImportFile is runImport for a file of any format.
func runImportFile(t *testing.T, fileName, fileData string, flags ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	dir := t.TempDir()
	for name, data := range map[string]string{"a.ledger": importJournal, fileName: fileData} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := append([]string{"-f", "a.ledger", "import", "Assets:Bank:Checking", fileName}, flags...)
	cmd := exec.Command(os.Args[0], "-test.run=^Test_importCSVHelper$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LEDGER_TEST_IMPORT="+strings.Join(args, "\n"))
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	var exitErr *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return outBuf.String(), errBuf.String(), cmd.ProcessState.ExitCode()
}

func Test_importCSV_balance(t *testing.T) {
	const csvData = `Date,Description,Amount
01/05/2026,Coffee Bar,4.50
01/06/2026,Rent,"1,250.00"
01/07/2026,Laptop,$899.99
01/08/2026,Groceries,82.10
01/09/2026,Refund,(45.00)
01/10/2026,Card check,
`
	tests := []struct {
		name  string
		flags []string
		want  string
	}{
		// 1280.00 - 4.50 - 1250.00 - 899.99 - 82.10 + 45.00
		{"plain", nil, "-911.59"},
		// 1280.00 + 2191.59
		{"neg", []string{"--neg"}, "3471.59"},
		// 1280.00 - 2 * 2191.59
		{"scale", []string{"--scale", "2"}, "-3103.18"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, exitCode := runImport(t, csvData, tt.flags...)
			if exitCode != 0 || stderr != "" {
				t.Fatalf("exit code %d, stderr:\n%s", exitCode, stderr)
			}
			trans, err := ledger.ParseLedger(strings.NewReader(importJournal + "\n" + stdout))
			if err != nil {
				t.Fatalf("output is not a valid ledger: %v\n%s", err, stdout)
			}
			if len(trans) != 7 {
				t.Errorf("got %d transactions, want 7", len(trans))
			}
			for _, bal := range ledger.GetBalances(trans, []string{"Assets:Bank:Checking"}) {
				if bal.Name == "Assets:Bank:Checking" {
					if got := bal.Balance.StringFixedBank(); got != tt.want {
						t.Errorf("balance = %s, want %s", got, tt.want)
					}
					return
				}
			}
			t.Error("no balance for Assets:Bank:Checking")
		})
	}
}

func Test_importCSV_unreadable(t *testing.T) {
	// The note on line 2 goes on to line 3. Opening is in the journal already,
	// so its amount is not needed.
	stdout, stderr, exitCode := runImport(t, `Posting Date,Payee,Amount (EUR),Note
01/05/2026,Coffee Bar,4.50,"two
lines"
01/06/2026,Rent,"1.250,00",
01/01/2026,Opening,see note,
25/01/2026,Laptop,899.99,
`)
	if exitCode != 1 {
		t.Errorf("exit code = %d, want 1", exitCode)
	}
	if stdout != "" {
		t.Errorf("nothing should be imported, got:\n%s", stdout)
	}
	want := `bank.csv:4: unable to read Amount (EUR) "1.250,00"
bank.csv:6: unable to read Posting Date "25/01/2026" with date format "01/02/2006"
`
	if rest, ok := strings.CutPrefix(stderr, want); !ok || !strings.HasSuffix(rest, " nothing imported, unable to read 2 of 4 rows\n") {
		t.Errorf("stderr = \n%s\nwant\n%s... nothing imported, unable to read 2 of 4 rows", stderr, want)
	}
}

func Test_importCSV_unreadableLimit(t *testing.T) {
	_, stderr, _ := runImport(t, "Date,Payee,Amount\n"+strings.Repeat("2026-01-05,Coffee Bar,4.50\n", 12))
	if got := strings.Count(stderr, "bank.csv:"); got != 10 {
		t.Errorf("listed %d rows, want 10", got)
	}
	if !strings.Contains(stderr, "unable to read 12 of 12 rows") {
		t.Errorf("no total in stderr:\n%s", stderr)
	}
}

func Test_importCSV_byteOrderMark(t *testing.T) {
	const bom = "\ufeff"
	const quoted = `"Date","Description","Amount"
"01/05/2026","Coffee Bar","4.50"
`
	const plain = `Date,Description,Amount
01/05/2026,Coffee Bar,4.50
`
	want, _, _ := runImport(t, plain)
	if !strings.HasPrefix(want, "2026/01/05 Coffee Bar\n") {
		t.Fatalf("not imported without a byte order mark:\n%s", want)
	}
	const noColumns = "Unable to find columns required from header field names.\n"
	tests := []struct {
		name    string
		csvData string
		want    string
	}{
		{"quoted", quoted, want},
		{"quoted with mark", bom + quoted, want},
		{"plain with mark", bom + plain, want},
		// only the start of the file is special
		{"mark in a field", strings.Replace(plain, "Coffee", bom+"Coffee", 1), strings.Replace(want, "Coffee", bom+"Coffee", 1)},
		{"only a mark", bom, noColumns},
		{"empty", "", noColumns},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, exitCode := runImport(t, tt.csvData)
			if exitCode != 0 || stderr != "" {
				t.Fatalf("exit code %d, stderr:\n%s", exitCode, stderr)
			}
			if stdout != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", stdout, tt.want)
			}
		})
	}
}
