package cmd

import (
	"regexp"
	"strings"
	"testing"

	"github.com/howeyc/ledger"
)

func camtStatement(entries string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.08"><BkToCstmrStmt><Stmt>
<Acct><Id><IBAN>XX01</IBAN></Id><Ccy>EUR</Ccy><Ownr><Nm>My Company</Nm></Ownr></Acct>
` + entries + "</Stmt></BkToCstmrStmt></Document>\n"
}

func Test_importCamt_balance(t *testing.T) {
	data := camtStatement(`<Ntry><Amt Ccy="EUR">4.50</Amt><CdtDbtInd>DBIT</CdtDbtInd><Sts><Cd>BOOK</Cd></Sts>
<BookgDt><Dt>2026-01-05</Dt></BookgDt><AddtlNtryInf>Card
payment</AddtlNtryInf></Ntry>
<Ntry><Amt Ccy="EUR">1250.00</Amt><CdtDbtInd>DBIT</CdtDbtInd><Sts>BOOK</Sts>
<BookgDt><Dt>2026-01-06</Dt></BookgDt><BkTxCd><Prtry><Cd>TRF
1</Cd></Prtry></BkTxCd><NtryDtls>
<TxDtls><RltdPties><Dbtr><Nm>My Company</Nm></Dbtr><Cdtr><Nm>Landlord</Nm></Cdtr></RltdPties></TxDtls></NtryDtls></Ntry>
<Ntry><Amt Ccy="EUR">300.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts><Cd>BOOK</Cd></Sts>
<BookgDt><DtTm>2026-01-07T09:00:00</DtTm></BookgDt><NtryDtls>
<TxDtls><RltdPties><Dbtr><Pty><Nm>Customer</Nm></Pty></Dbtr><Cdtr><Pty><Nm>My Company</Nm></Pty></Cdtr></RltdPties></TxDtls></NtryDtls></Ntry>
<Ntry><Amt Ccy="EUR">45.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><RvslInd>true</RvslInd><Sts><Cd>BOOK</Cd></Sts>
<BookgDt><Dt>2026-01-08</Dt></BookgDt><NtryDtls>
<TxDtls><RltdPties><Dbtr><Pty><Nm>My Company</Nm></Pty></Dbtr><Cdtr><Pty><Nm>Shop</Nm></Pty></Cdtr></RltdPties></TxDtls></NtryDtls></Ntry>
<Ntry><Amt Ccy="EUR">99.00</Amt><CdtDbtInd>DBIT</CdtDbtInd><Sts><Cd>PDNG</Cd></Sts><AddtlNtryInf>Hold</AddtlNtryInf></Ntry>
`)
	tests := []struct {
		name  string
		flags []string
		want  string
	}{
		// 1280.00 - 4.50 - 1250.00 + 300.00 + 45.00, without the pending 99.00
		{"plain", nil, "370.50"},
		// 1280.00 + 2 * -909.50
		{"scale", []string{"--scale", "2"}, "-539.00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, exitCode := runImportFile(t, "bank.xml", data, tt.flags...)
			if exitCode != 0 || !strings.HasSuffix(stderr, " left out 1 of 5 entries that are not booked\n") {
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
			want := "2026/01/01 Opening, 2026/01/05 Card payment, 2026/01/06 Landlord, 2026/01/07 Customer, 2026/01/08 Shop"
			if strings.Join(got, ", ") != want {
				t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
			}
			if !strings.Contains(stdout, ";TRF 1\n") {
				t.Errorf("no comment with the code in:\n%s", stdout)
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

func Test_importCamt_unreadable(t *testing.T) {
	entry := func(amount, ind, status, date string) string {
		return `<Ntry><Amt Ccy="EUR">` + amount + "</Amt><CdtDbtInd>" + ind + "</CdtDbtInd><Sts><Cd>" + status +
			"</Cd></Sts><BookgDt><Dt>" + date + "</Dt></BookgDt><AddtlNtryInf>Snack</AddtlNtryInf></Ntry>\n"
	}
	good := entry("4.50", "DBIT", "BOOK", "2026-01-05")
	badAmount := entry("1.250,00", "DBIT", "BOOK", "2026-01-05")
	limited := ""
	for _, line := range []string{"4", "5", "6", "7", "8", "9", "10", "11", "12", "13"} {
		limited += "bank.xml:" + line + `: unable to read Amt "1.250,00"` + "\n"
	}
	tests := []struct {
		name string
		data string
		want string
	}{
		{"entries", camtStatement(good + badAmount + entry("4.50", "", "BOOK", "2026-01-05") + good +
			entry("4.50", "CRDT", "BOOK", "05.01.2026") + entry("4.50", "CRDT", "HOLD", "2026-01-05")),
			`bank.xml:5: unable to read Amt "1.250,00"
bank.xml:6: unable to read CdtDbtInd ""
bank.xml:8: unable to read BookgDt "05.01.2026"
bank.xml:9: unable to read Sts "HOLD"
nothing imported, unable to read 4 of 6 entries
`},
		{"list is limited", camtStatement(strings.Repeat(badAmount, 12)),
			limited + "nothing imported, unable to read 12 of 12 entries\n"},
		{"file", "<Document></Document>", "bank.xml: unable to read statement: no CAMT.053 statement found\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, exitCode := runImportFile(t, "bank.xml", tt.data)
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
