package qfx_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/howeyc/ledger/decimal"
	"github.com/howeyc/ledger/ledger/cmd/internal/import/qfx"
)

const sgmlHeader = `OFXHEADER:100
DATA:OFXSGML
VERSION:102
SECURITY:NONE
ENCODING:USASCII
CHARSET:1252
COMPRESSION:NONE
OLDFILEUID:NONE
NEWFILEUID:NONE

`

// bank wraps transactions in a bank statement for an account.
func bank(account, transactions string) string {
	return `<BANKMSGSRSV1><STMTTRNRS><TRNUID>0<STATUS><CODE>0<SEVERITY>INFO</STATUS>
<STMTRS><CURDEF>USD<BANKACCTFROM><BANKID>1001<ACCTID>` + account + `<ACCTTYPE>CHECKING</BANKACCTFROM>
<BANKTRANLIST><DTSTART>20260101<DTEND>20260131
` + transactions + `
</BANKTRANLIST><LEDGERBAL><BALAMT>1.00<DTASOF>20260131</LEDGERBAL></STMTRS></STMTTRNRS></BANKMSGSRSV1>`
}

func card(transactions string) string {
	return `<CREDITCARDMSGSRSV1><CCSTMTTRNRS><CCSTMTRS><CCACCTFROM><ACCTID>4000</CCACCTFROM>
<BANKTRANLIST>` + transactions + `</BANKTRANLIST></CCSTMTRS></CCSTMTTRNRS></CREDITCARDMSGSRSV1>`
}

func ofx(content string) string {
	return "<OFX>\n" + content + "\n</OFX>\n"
}

const coffee = "<STMTTRN><TRNTYPE>DEBIT<DTPOSTED>20260105<TRNAMT>-4.50<FITID>a1<NAME>Coffee Bar</STMTTRN>"

func TestParseQFX_formats(t *testing.T) {
	// Every tag on its own line, with a value that goes on, a blank element, and
	// names in aggregates that are not the name of the transaction.
	const lines = `<STMTTRN>
<TRNTYPE>CHECK
<DTPOSTED>20260105120000.000[-5:EST]
<TRNAMT>-4.50
<FITID>a1
<CHECKNUM>
<PAYEE>
<NAME>Coffee
Bar
<CITY>Springfield
</PAYEE>
<BANKACCTTO>
<ACCTID>2
</BANKACCTTO>
<MEMO>
</STMTTRN>`
	coffeeLines := qfx.StmtTrn{TrnType: "CHECK", DtPosted: "20260105120000.000[-5:EST]", TrnAmt: "-4.50", FitID: "a1", Name: "Coffee Bar"}
	coffeeEntry := qfx.StmtTrn{TrnType: "DEBIT", DtPosted: "20260105", TrnAmt: "-4.50", FitID: "a1", Name: "Coffee Bar"}
	memo := func(s string) qfx.StmtTrn { return qfx.StmtTrn{Memo: s} }

	tests := []struct {
		name string
		data string
		want []qfx.StmtTrn
	}{
		{"no end tags", sgmlHeader + ofx(bank("1", lines)), []qfx.StmtTrn{coffeeLines}},
		{"no end tags, CRLF", strings.ReplaceAll(sgmlHeader+ofx(bank("1", lines)), "\n", "\r\n"), []qfx.StmtTrn{coffeeLines}},
		{"no end tags, one line", sgmlHeader + ofx(bank("1", coffee)), []qfx.StmtTrn{coffeeEntry}},
		{"some end tags", sgmlHeader + ofx(bank("1", "<STMTTRN><NAME>A</NAME><FITID> 1 <MEMO>B</MEMO></STMTTRN>")),
			[]qfx.StmtTrn{{Name: "A", FitID: "1", Memo: "B"}}},
		{"xml", `<?xml version="1.0"?>` + ofx("<BANKMSGSRSV1><STMTTRNRS><STMTRS><BANKTRANLIST><STMTTRN><NAME/><FITID>1</FITID><MEMO> B  C </MEMO>\n</STMTTRN></BANKTRANLIST></STMTRS></STMTTRNRS></BANKMSGSRSV1>"),
			[]qfx.StmtTrn{{FitID: "1", Memo: " B  C "}}},
		{"credit card", ofx(card(coffee)), []qfx.StmtTrn{coffeeEntry}},
		{"NAME before PAYEE", ofx(card("<STMTTRN><PAYEE><NAME>A</PAYEE><NAME>B</STMTTRN>")), []qfx.StmtTrn{{Name: "B"}}},
		{"same account twice", ofx(bank("1", coffee) + bank("1", coffee)), []qfx.StmtTrn{coffeeEntry, coffeeEntry}},
		{"other account without transactions", ofx(bank("2", "") + bank("1", coffee) + bank("3", "")), []qfx.StmtTrn{coffeeEntry}},
		{"two documents", sgmlHeader + ofx(bank("1", coffee)) + sgmlHeader + ofx(bank("1", coffee)), []qfx.StmtTrn{coffeeEntry, coffeeEntry}},
		{"no transactions", ofx(bank("1", "")), nil},
		{"pending transactions", ofx(strings.Replace(bank("1", coffee), "<LEDGERBAL>",
			"<BANKTRANLISTP><STMTTRNP><TRNAMT>-9.00<NAME>Hold</STMTTRNP></BANKTRANLISTP><LEDGERBAL>", 1)), []qfx.StmtTrn{coffeeEntry}},
		{"after the document", ofx(bank("1", coffee)) + "\x1a</x>", []qfx.StmtTrn{coffeeEntry}},
		{"entities", ofx(card("<STMTTRN><MEMO>AT&amp;T &lt;x&gt;&nbsp;&#233;</STMTTRN>")), []qfx.StmtTrn{memo("AT&T <x> é")}},
		{"single &", ofx(card("<STMTTRN><MEMO>AT&T M & S</STMTTRN>")), []qfx.StmtTrn{memo("AT&T M & S")}},
		{"CDATA", ofx(card("<STMTTRN><MEMO><![CDATA[A & <B>]]></STMTTRN>")), []qfx.StmtTrn{memo("A & <B>")}},
		{"UTF-8", sgmlHeader + ofx(card("<STMTTRN><MEMO>Café €</STMTTRN>")), []qfx.StmtTrn{memo("Café €")}},
		{"Windows-1252", sgmlHeader + ofx(card("<STMTTRN><MEMO>Caf\xe9 \x80 \x9f</STMTTRN>")), []qfx.StmtTrn{memo("Café € Ÿ")}},
		{"Windows-1252 xml", `<?xml version="1.0" encoding="Windows-1252"?>` + ofx(card("<STMTTRN><MEMO>Caf\xe9 \x80</MEMO></STMTTRN>")), []qfx.StmtTrn{memo("Café €")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := qfx.ParseQFX(strings.NewReader(tt.data))
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				got[i].Line = 0 // see TestParseQFX_line
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestParseQFX_line(t *testing.T) {
	entries, err := qfx.ParseQFX(strings.NewReader("<OFX>\r\n" + card("\r\n"+coffee+"\r\n\r\n"+coffee) + "</OFX>"))
	if err != nil {
		t.Fatal(err)
	}
	// <OFX> is line 1, card has a line break before BANKTRANLIST
	if len(entries) != 2 || entries[0].Line != 4 || entries[1].Line != 6 {
		t.Errorf("got %+v, want lines 4 and 6", entries)
	}
}

func TestParseQFX_errors(t *testing.T) {
	full := ofx(bank("1", coffee))
	tests := []struct {
		name string
		data string
		want string
	}{
		{"empty", "", "</OFX> is missing"},
		{"not OFX", "Date,Payee,Amount\n", "</OFX> is missing"},
		{"cut off after a transaction", full[:strings.Index(full, "</STMTTRN>")+len("</STMTTRN>")], "</OFX> is missing"},
		{"second document cut off", full + full[:strings.Index(full, "</STMTTRN>")], "</OFX> is missing"},
		{"transaction without end", ofx(bank("1", strings.TrimSuffix(coffee, "</STMTTRN>"))), "line 5: <STMTTRN> has no end tag"},
		{"list without end", strings.Replace(full, "</BANKTRANLIST>", "", 1), "line 4: <BANKTRANLIST> has no end tag"},
		{"end without start", ofx("</BANKTRANLIST>"), "line 2: unexpected </BANKTRANLIST>"},
		{"end twice", ofx("<BANKTRANLIST></BANKTRANLIST></BANKTRANLIST>"), "line 2: unexpected </BANKTRANLIST>"},
		{"unescaped <", ofx(card("<STMTTRN><MEMO>A < B</STMTTRN>")), "syntax error"},
		{"no statement", ofx("<INVSTMTMSGSRSV1></INVSTMTMSGSRSV1>"), "no bank or credit card statement"},
		{"two accounts", ofx(bank("1", coffee) + bank("2", coffee)), "more than one account: 1001 1 CHECKING and 1001 2 CHECKING"},
		{"bank and card", ofx(bank("1", coffee) + card(coffee)), "more than one account: 1001 1 CHECKING and 4000"},
		{"other encoding", `<?xml version="1.0" encoding="Shift_JIS"?>` + full, `unsupported encoding "Shift_JIS"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := qfx.ParseQFX(strings.NewReader(tt.data))
			if err == nil || !strings.Contains(err.Error(), tt.want) || got != nil {
				t.Errorf("got %+v, %v, want an error with %q", got, err, tt.want)
			}
		})
	}
}

func TestStmtTrn_Amount(t *testing.T) {
	// want is in thousandths
	valid := map[string]decimal.Decimal{
		"-4.50": -4500, "4.5": 4500, "+4.50": 4500, " -4.50 ": -4500, "550": 550000, "550.": 550000,
		".5": 500, "-.5": -500, "-0.25": -250, "1.250": 1250, "1.23456": 1234, "0.00": 0,
		"-4,50": -4500, "4,5": 4500, "-0,25": -250, ",5": 500,
	}
	for in, want := range valid {
		if got, err := (qfx.StmtTrn{TrnAmt: in}).Amount(); err != nil || got != want {
			t.Errorf("Amount(%q) = %d, %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", " ", "-", ".", ",", "n/a", "1,250", "1,250.00", "1.250,00", "1.2.3", "4.500 USD", "4.50-",
		"(4.50)", "$4.50", "+-4.50", "--4.50", "1 250.00", "1e3", "1234567890123456789",
	} {
		if got, err := (qfx.StmtTrn{TrnAmt: in}).Amount(); err == nil {
			t.Errorf("Amount(%q) = %d, want an error", in, got)
		}
	}
}

func TestStmtTrn_Date(t *testing.T) {
	// All forms of OFX 2.2 section 3.2.8. In GMT the last ones are on another day.
	for _, in := range []string{
		"20260105", " 20260105 ", "20260105120000", "20260105120000.000", "20260105120000[-8]",
		"20260105235900.124[-5:EST]", "20260105001500.000 [+5.50:IST]",
	} {
		got, err := qfx.StmtTrn{DtPosted: in}.Date()
		if err != nil || got.Format("2006-01-02 15:04") != "2026-01-05 00:00" {
			t.Errorf("Date(%q) = %v, %v, want 2026-01-05", in, got, err)
		}
	}
	for _, in := range []string{"", "2026", "2026-01-05", "20261340", "00000000", "01/05/2026"} {
		if got, err := (qfx.StmtTrn{DtPosted: in}).Date(); err == nil {
			t.Errorf("Date(%q) = %v, want an error", in, got)
		}
	}
}

func TestStmtTrn_Payee(t *testing.T) {
	for _, tt := range []struct{ memo, name, trnType, want string }{
		{"Memo", "Name", "DEBIT", "Memo"},
		{"", "Name", "DEBIT", "Name"},
		{"  ", "Name", "DEBIT", "Name"},
		{"", "", "DEBIT", "DEBIT"},
		{"", "", "", "unknown"},
	} {
		got := qfx.StmtTrn{Memo: tt.memo, Name: tt.name, TrnType: tt.trnType}.Payee()
		if got != tt.want {
			t.Errorf("%s = %q, want %q", fmt.Sprintf("%+v", tt), got, tt.want)
		}
	}
}
