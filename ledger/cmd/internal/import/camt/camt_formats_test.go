package camt_test

import (
	"strings"
	"testing"

	"github.com/howeyc/ledger/decimal"
	"github.com/howeyc/ledger/ledger/cmd/internal/import/camt"
)

const acct = "<Acct><Id><IBAN>XX01</IBAN></Id><Ccy>EUR</Ccy><Ownr><Nm>My Company</Nm></Ownr></Acct>"

func document(content string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.08"><BkToCstmrStmt>` + content + "</BkToCstmrStmt></Document>\n"
}

// parseEntry parses a statement with a single entry.
func parseEntry(t *testing.T, content string) camt.Ntry {
	t.Helper()
	entries, err := camt.ParseCamt(strings.NewReader(document("<Stmt>" + acct + "<Ntry>" + content + "</Ntry></Stmt>")))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	return entries[0]
}

func TestParseCamt_statements(t *testing.T) {
	stmt := func(id, ccy string, refs ...string) string {
		s := "<Stmt><Acct><Id>" + id + "</Id><Ccy>" + ccy + "</Ccy></Acct>\n"
		for _, ref := range refs {
			s += "<Ntry><NtryRef>" + ref + "</NtryRef></Ntry>\n"
		}
		return s + "</Stmt>\n"
	}
	const a, b = "<IBAN>A</IBAN>", "<IBAN>B</IBAN>"
	const other = "<Othr><Id>1</Id></Othr>"
	tests := []struct {
		name string
		data string
		want string // references with their lines, or the error
	}{
		{"one statement", document(stmt(a, "EUR", "1", "2")), "1:3 2:4"},
		{"same account twice", document(stmt(a, "EUR", "1") + stmt(a, "EUR", "2")), "1:3 2:6"},
		{"other account without entries", document(stmt(b, "EUR") + stmt(a, "EUR", "1") + stmt(b, "EUR")), "1:5"},
		{"no entries", document(stmt(a, "EUR")), ""},
		{"namespace prefix", strings.NewReplacer("</", "</n:", "<?", "<?", "<", "<n:", "xmlns=", "xmlns:n=").Replace(
			"<Document xmlns=\"x\"><BkToCstmrStmt>" + stmt(a, "EUR", "1") + "</BkToCstmrStmt></Document>"), "1:2"},
		{"two accounts", document(stmt(a, "EUR", "1") + stmt(b, "EUR", "2")), `more than one account: "A EUR" and "B EUR"`},
		{"two accounts, no IBAN", document(stmt(other, "EUR", "1") + stmt("<Othr><Id>2</Id></Othr>", "EUR", "2")), `"1 EUR" and "2 EUR"`},
		{"two currencies", document(stmt(a, "EUR", "1") + stmt(a, "USD", "2")), `"A EUR" and "A USD"`},
		{"no statement", document(""), "no CAMT.053 statement"},
		{"account report", "<Document><BkToCstmrAcctRpt><Rpt></Rpt></BkToCstmrAcctRpt></Document>", "no CAMT.053 statement"},
		{"cut off", strings.TrimSuffix(document(stmt(a, "EUR", "1")), "</Document>\n"), "syntax error"},
		{"not XML", "Date,Payee,Amount\n", "EOF"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entries, err := camt.ParseCamt(strings.NewReader(tt.data))
			if err != nil {
				if tt.want == "" || !strings.Contains(err.Error(), tt.want) || entries != nil {
					t.Errorf("got %v, %v, want %q", entries, err, tt.want)
				}
				return
			}
			var got []string
			for _, entry := range entries {
				got = append(got, entry.NtryRef+":"+string(rune('0'+entry.Line)))
			}
			if strings.Join(got, " ") != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNtry_Amount(t *testing.T) {
	const credit, debit = "<CdtDbtInd>CRDT</CdtDbtInd>", "<CdtDbtInd>DBIT</CdtDbtInd>"
	// want is in thousandths
	valid := []struct {
		in   string
		want decimal.Decimal
	}{
		{`<Amt Ccy="EUR">4.50</Amt>` + credit, 4500},
		{`<Amt Ccy="EUR">4.50</Amt>` + debit, -4500},
		// a reversal has the sign of what happens now
		{`<Amt Ccy="EUR">4.50</Amt><RvslInd>true</RvslInd>` + credit, 4500},
		{`<Amt Ccy="EUR">4.50</Amt><RvslInd>true</RvslInd>` + debit, -4500},
		{"<Amt>\n 1250 \n</Amt><CdtDbtInd>\n DBIT \n</CdtDbtInd>", -1250000},
		{"<Amt>+.5</Amt>" + credit, 500},
		{"<Amt>5.</Amt>" + credit, 5000},
		{"<Amt>1.250</Amt>" + credit, 1250},
		{"<Amt>1.23456</Amt>" + credit, 1234},
		{"<Amt>0.00</Amt>" + debit, 0},
	}
	for _, tt := range valid {
		if got, err := parseEntry(t, tt.in).Amount(); err != nil || got != tt.want {
			t.Errorf("Amount of %s = %d, %v, want %d", tt.in, got, err, tt.want)
		}
	}

	for _, in := range []string{
		"", " ", ".", "+", "-4.50", "4,50", "1,250.00", "1.250,00", "1 250.00", "4.500 EUR", "n/a", "1e3", "1.2.3", "1234567890123456789",
	} {
		if got, err := parseEntry(t, "<Amt>"+in+"</Amt>"+credit).Amount(); err == nil || !strings.Contains(err.Error(), "unable to read Amt") {
			t.Errorf("Amount(%q) = %d, %v, want an error", in, got, err)
		}
	}
	for in, want := range map[string]string{
		"<Amt>1.00</Amt>":                         `unable to read CdtDbtInd ""`,
		"<Amt>1.00</Amt><CdtDbtInd>C</CdtDbtInd>": `unable to read CdtDbtInd "C"`,
		`<Amt Ccy="USD">1.00</Amt>` + credit:      "Amt is in USD, but the account is in EUR",
	} {
		if got, err := parseEntry(t, in).Amount(); err == nil || err.Error() != want {
			t.Errorf("Amount of %s = %d, %v, want %s", in, got, err, want)
		}
	}
}

func TestNtry_noAccountDetails(t *testing.T) {
	const entry = `<Ntry><Amt Ccy="EUR">4.50</Amt><CdtDbtInd>CRDT</CdtDbtInd><NtryDtls><TxDtls><RltdPties>
<Cdtr><Pty><Nm>My Company</Nm></Pty></Cdtr></RltdPties></TxDtls></NtryDtls><AddtlNtryInf>Transfer</AddtlNtryInf></Ntry>`
	for _, acct := range []string{"", "<Acct><Ccy>\nEUR\n</Ccy></Acct>"} {
		entries, err := camt.ParseCamt(strings.NewReader(document("<Stmt>" + acct + entry + "</Stmt>")))
		if err != nil || len(entries) != 1 {
			t.Fatalf("got %v, %v", entries, err)
		}
		if got, err := entries[0].Amount(); err != nil || got != 4500 {
			t.Errorf("Amount with account %q = %d, %v, want 4500", acct, got, err)
		}
		if got := entries[0].Payee(); got != "Transfer" {
			t.Errorf("Payee with account %q = %q, want Transfer", acct, got)
		}
	}
}

func TestNtry_Date(t *testing.T) {
	// In UTC some of these are on another day
	for _, in := range []string{
		"<Dt>2026-01-05</Dt>", "<Dt>\n2026-01-05\n</Dt>", "<Dt>2026-01-05Z</Dt>", "<Dt>2026-01-05+01:00</Dt>",
		"<DtTm>2026-01-05T00:15:00+01:00</DtTm>", "<DtTm>2026-01-05T23:59:00.916737-05:00</DtTm>",
		"<DtTm>2026-01-05T10:00:00Z</DtTm>", "<DtTm>2026-01-05T10:00:00</DtTm>", "<DtTm>2026-01-05T10:00:00.123</DtTm>",
	} {
		got, err := parseEntry(t, "<BookgDt>"+in+"</BookgDt>").Date()
		if err != nil || got.Format("2006-01-02") != "2026-01-05" {
			t.Errorf("Date of %s = %v, %v, want 2026-01-05", in, got, err)
		}
	}
	for _, in := range []string{
		"", "<Dt></Dt>", "<Dt>05.01.2026</Dt>", "<Dt>2026-13-01</Dt>", "<Dt>20260105</Dt>", "<Dt>2026-01-05x</Dt>", "<DtTm>2026-01-05T</DtTm>",
	} {
		if got, err := parseEntry(t, "<BookgDt>"+in+"</BookgDt><ValDt><Dt>2026-01-05</Dt></ValDt>").Date(); err == nil {
			t.Errorf("Date of %q = %v, want an error", in, got)
		}
	}
}

func TestNtry_Booked(t *testing.T) {
	tests := []struct {
		in      string
		want    bool
		wantErr bool
	}{
		{"<Sts><Cd>BOOK</Cd></Sts>", true, false},
		{"<Sts>\n<Cd>BOOK</Cd>\n</Sts>", true, false},
		{"<Sts>BOOK</Sts>", true, false},
		{"", true, false},
		{"<Sts><Cd>PDNG</Cd></Sts>", false, false},
		{"<Sts>PDNG</Sts>", false, false},
		{"<Sts>INFO</Sts>", false, false},
		{"<Sts><Cd>FUTR</Cd></Sts>", false, false},
		{"<Sts><Prtry>On hold</Prtry></Sts>", false, true},
	}
	for _, tt := range tests {
		if got, err := parseEntry(t, tt.in).Booked(); got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("Booked of %q = %v, %v, want %v, error %v", tt.in, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestNtry_Payee(t *testing.T) {
	const credit, debit = "<CdtDbtInd>CRDT</CdtDbtInd>", "<CdtDbtInd>DBIT</CdtDbtInd>"
	const reversal = "<RvslInd>true</RvslInd>"
	const info = "<AddtlNtryInf>Transfer</AddtlNtryInf>"
	tx := func(dbtr, cdtr string) string {
		return "<TxDtls><RltdPties>" + dbtr + cdtr + "</RltdPties></TxDtls>"
	}
	dtls := func(s string) string { return "<NtryDtls>" + s + "</NtryDtls>" }
	dbtr := func(name string) string { return "<Dbtr><Pty><Nm>" + name + "</Nm></Pty></Dbtr>" }
	cdtr := func(name string) string { return "<Cdtr><Pty><Nm>" + name + "</Nm></Pty></Cdtr>" }
	paid := dtls(tx(dbtr("My Company"), cdtr("Shop")))
	received := dtls(tx(dbtr("Customer"), cdtr("My Company")))

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"paid", debit + paid + info, "Shop"},
		{"received", credit + received + info, "Customer"},
		{"received, older version", credit + dtls(tx("<Dbtr><Nm>Customer</Nm></Dbtr>", "<Cdtr><Nm>My Company</Nm></Cdtr>")), "Customer"},
		{"paid, older version", debit + dtls(tx("", "<Cdtr><Nm>Shop</Nm></Cdtr>")), "Shop"},
		{"received, line breaks", "<CdtDbtInd>\nCRDT\n</CdtDbtInd>" + dtls(tx(dbtr("Customer"), cdtr("Me"))), "Customer"},
		// Parties without the owner's name, so that only the reversal tells
		{"payment returned", credit + reversal + dtls(tx(dbtr("Me"), cdtr("Shop"))), "Shop"},
		{"payment returned, 1", credit + "<RvslInd>1</RvslInd>" + dtls(tx(dbtr("Me"), cdtr("Shop"))), "Shop"},
		{"collection returned", debit + reversal + dtls(tx(dbtr("Customer"), cdtr("Me"))), "Customer"},
		{"not a reversal", credit + "<RvslInd>false</RvslInd>" + dtls(tx(dbtr("Customer"), cdtr("Me"))), "Customer"},
		{"payment returned, not marked", credit + paid, "Shop"},
		{"owner in capitals", credit + dtls(tx(dbtr("MY COMPANY"), cdtr("Shop"))), "Shop"},
		{"own accounts", debit + dtls(tx(dbtr("My Company"), cdtr("My Company"))), "My Company"},
		{"only the owner", debit + dtls(tx("", cdtr("My Company"))), "My Company"},
		{"payer missing", credit + dtls(tx("", cdtr("My Company"))) + info, "Transfer"},
		{"blank name", debit + dtls(tx("", cdtr("\n "))) + info, "Transfer"},
		{"no details", debit + info, "Transfer"},
		{"remittance", debit + dtls("<TxDtls><RmtInf><Ustrd>Invoice 1</Ustrd><Ustrd>May</Ustrd></RmtInf></TxDtls>") +
			"<BkTxCd><Prtry><Cd>TRF</Cd></Prtry></BkTxCd>", "Invoice 1 May"},
		{"code", debit + "<BkTxCd><Prtry><Cd>TRF</Cd></Prtry></BkTxCd>", "TRF"},
		{"nothing", debit, "unknown"},
		{"line breaks", debit + dtls(tx("", cdtr("Shop\r\n  and Co"))), "Shop and Co"},
		{"spaces are kept", debit + dtls(tx("", cdtr("Shop  Co "))), "Shop  Co "},
		{"batch", debit + dtls(tx("", cdtr("A"))+tx("", cdtr("B"))) + info, "Transfer"},
		{"batch in two details", debit + dtls(tx("", cdtr("A"))) + dtls(tx("", cdtr("B"))) + info, "Transfer"},
		{"batch, A B A", debit + dtls(tx("", cdtr("A"))+tx("", cdtr("B"))+tx("", cdtr("A"))) + info, "Transfer"},
		{"batch, first without name", debit + dtls(tx("", "")+tx("", cdtr("B"))) + info, "Transfer"},
		{"batch to one party", debit + dtls(tx("", cdtr("A"))+tx("", cdtr("A"))) + info, "A"},
		{"batch remittance", debit + dtls("<TxDtls><RmtInf><Ustrd>X</Ustrd></RmtInf></TxDtls>"+tx("", "")), "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseEntry(t, tt.in).Payee(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
