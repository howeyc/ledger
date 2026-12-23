package cmd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/howeyc/ledger"
)

// runQFXImport is runImport for an OFX file.
func runQFXImport(t *testing.T, ofxData string, flags ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	dir := t.TempDir()
	for name, data := range map[string]string{"a.ledger": importJournal, "bank.ofx": ofxData} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := append([]string{"-f", "a.ledger", "import", "Assets:Bank:Checking", "bank.ofx"}, flags...)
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

const qfxTransactions = `<BANKTRANLIST>
<DTSTART>20260101
<DTEND>20260131
<STMTTRN>
<TRNTYPE>POS
<DTPOSTED>20260105120000.000[-5:EST]
<TRNAMT>-4.50
<FITID>a1
<NAME>Coffee Bar
</STMTTRN>
<STMTTRN>
<TRNTYPE>CHECK
<DTPOSTED>20260106
<TRNAMT>-1250.00
<FITID>a2
</STMTTRN>
<STMTTRN>
<TRNTYPE>CREDIT
<DTPOSTED>20260109
<TRNAMT>+45,00
<FITID>a3
<NAME>Shop
<MEMO>Refund A&amp;B
</STMTTRN>
</BANKTRANLIST>
`

func Test_importQFX_balance(t *testing.T) {
	bank := "OFXHEADER:100\nDATA:OFXSGML\nVERSION:102\n\n<OFX>\n<BANKMSGSRSV1>\n<STMTTRNRS>\n<STMTRS>\n" +
		qfxTransactions + "</STMTRS>\n</STMTTRNRS>\n</BANKMSGSRSV1>\n</OFX>\n"
	card := "OFXHEADER:100\nDATA:OFXSGML\nVERSION:102\n\n<OFX>\n<CREDITCARDMSGSRSV1>\n<CCSTMTTRNRS>\n<CCSTMTRS>\n" +
		qfxTransactions + "</CCSTMTRS>\n</CCSTMTTRNRS>\n</CREDITCARDMSGSRSV1>\n</OFX>\n"
	tests := []struct {
		name  string
		data  string
		flags []string
		want  string
	}{
		// 1280.00 - 4.50 - 1250.00 + 45.00
		{"bank", bank, nil, "70.50"},
		{"credit card", card, nil, "70.50"},
		// 1280.00 + 2 * -1209.50
		{"scale", bank, []string{"--scale", "2"}, "-1139.00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, exitCode := runQFXImport(t, tt.data, tt.flags...)
			if exitCode != 0 || stderr != "" {
				t.Fatalf("exit code %d, stderr:\n%s", exitCode, stderr)
			}
			trans, err := ledger.ParseLedger(strings.NewReader(importJournal + "\n" + stdout))
			if err != nil {
				t.Fatalf("output is not a valid ledger: %v\n%s", err, stdout)
			}
			var got []string
			for _, tran := range trans {
				got = append(got, tran.Date.Format("2006/01/02 ")+tran.Payee)
			}
			want := "2026/01/01 Opening, 2026/01/05 Coffee Bar, 2026/01/06 CHECK, 2026/01/09 Refund A&B"
			if strings.Join(got, ", ") != want {
				t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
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

func Test_importQFX_unreadable(t *testing.T) {
	statement := func(transactions string) string {
		return "<OFX><BANKMSGSRSV1><STMTTRNRS><STMTRS><BANKTRANLIST>\n" + transactions +
			"</BANKTRANLIST></STMTRS></STMTTRNRS></BANKMSGSRSV1></OFX>\n"
	}
	good := "<STMTTRN><DTPOSTED>20260105<TRNAMT>-4.50<NAME>Coffee Bar</STMTTRN>\n"
	badAmount := "<STMTTRN><DTPOSTED>20260106<TRNAMT>-1,250.00<NAME>Rent</STMTTRN>\n"
	badDate := "<STMTTRN><DTPOSTED>2026-01-07<TRNAMT>-1.00<NAME>Snack</STMTTRN>\n"
	tests := []struct {
		name string
		data string
		want string
	}{
		{"amount and date", statement(good + badAmount + good + badDate), `bank.ofx:3: unable to read TRNAMT "-1,250.00"
bank.ofx:5: unable to read DTPOSTED "2026-01-07"
nothing imported, unable to read 2 of 4 transactions
`},
		{"list is limited", statement(strings.Repeat(badAmount, 12)),
			strings.Join([]string{
				`bank.ofx:2: unable to read TRNAMT "-1,250.00"`, `bank.ofx:3: unable to read TRNAMT "-1,250.00"`,
				`bank.ofx:4: unable to read TRNAMT "-1,250.00"`, `bank.ofx:5: unable to read TRNAMT "-1,250.00"`,
				`bank.ofx:6: unable to read TRNAMT "-1,250.00"`, `bank.ofx:7: unable to read TRNAMT "-1,250.00"`,
				`bank.ofx:8: unable to read TRNAMT "-1,250.00"`, `bank.ofx:9: unable to read TRNAMT "-1,250.00"`,
				`bank.ofx:10: unable to read TRNAMT "-1,250.00"`, `bank.ofx:11: unable to read TRNAMT "-1,250.00"`,
				"nothing imported, unable to read 12 of 12 transactions\n"}, "\n")},
		{"file", "<OFX>\n", "bank.ofx: unable to read statement: no complete OFX document, </OFX> is missing\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, exitCode := runQFXImport(t, tt.data)
			if exitCode != 1 {
				t.Errorf("exit code = %d, want 1", exitCode)
			}
			if stdout != "" {
				t.Errorf("nothing should be imported, got:\n%s", stdout)
			}
			// The last line starts with the time
			stderr = regexp.MustCompile(`(?m)^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d `).ReplaceAllString(stderr, "")
			if stderr != tt.want {
				t.Errorf("stderr =\n%s\nwant\n%s", stderr, tt.want)
			}
		})
	}
}
