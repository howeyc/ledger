package camt

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/howeyc/ledger/decimal"
)

// XML structures for CAMT.053 format. Names are matched without the namespace,
// so the version of the format does not matter.
type Document struct {
	XMLName       xml.Name      `xml:"Document"`
	BkToCstmrStmt BkToCstmrStmt `xml:"BkToCstmrStmt"`
}

type BkToCstmrStmt struct {
	Stmt []Stmt `xml:"Stmt"`
}

type Stmt struct {
	Acct Acct   `xml:"Acct"`
	Ntry []Ntry `xml:"Ntry"`
}

type Acct struct {
	Id   Id     `xml:"Id"`
	Ccy  string `xml:"Ccy"`
	Ownr Party  `xml:"Ownr"`
}

type Id struct {
	IBAN string `xml:"IBAN"`
	Othr string `xml:"Othr>Id"`
}

type Ntry struct {
	Amt          Amount     `xml:"Amt"`
	CdtDbtInd    string     `xml:"CdtDbtInd"`
	RvslInd      string     `xml:"RvslInd"`
	Sts          Sts        `xml:"Sts"`
	BookgDt      BookgDt    `xml:"BookgDt"`
	BkTxCd       BkTxCd     `xml:"BkTxCd"`
	NtryRef      string     `xml:"NtryRef"`
	AddtlNtryInf string     `xml:"AddtlNtryInf"`
	NtryDtls     []NtryDtls `xml:"NtryDtls"`

	Line int  `xml:"-"` // line in the file where the entry starts
	Acct Acct `xml:"-"` // account of the statement
}

type Amount struct {
	Value string `xml:",chardata"`
	Ccy   string `xml:"Ccy,attr"`
}

// Sts has the status in Cd or Prtry, or as text in older versions.
type Sts struct {
	Value string `xml:",chardata"`
	Cd    string `xml:"Cd"`
	Prtry string `xml:"Prtry"`
}

type BookgDt struct {
	Dt   string `xml:"Dt"`
	DtTm string `xml:"DtTm"`
}

type BkTxCd struct {
	Prtry Prtry `xml:"Prtry"`
}

type Prtry struct {
	Cd string `xml:"Cd"`
}

type NtryDtls struct {
	TxDtls []TxDtls `xml:"TxDtls"`
}

type TxDtls struct {
	RltdPties RltdPties `xml:"RltdPties"`
	Ustrd     []string  `xml:"RmtInf>Ustrd"`
}

type RltdPties struct {
	Dbtr Party `xml:"Dbtr"`
	Cdtr Party `xml:"Cdtr"`
}

// Party has the name in Pty, or without it in older versions.
type Party struct {
	Nm    string `xml:"Nm"`
	PtyNm string `xml:"Pty>Nm"`
}

func (p Party) name() string {
	if name := singleLine(p.PtyNm); name != "" {
		return name
	}
	return singleLine(p.Nm)
}

// UnmarshalXML reads an entry and keeps the line it is on.
func (n *Ntry) UnmarshalXML(decoder *xml.Decoder, start xml.StartElement) error {
	type plain Ntry // without this method
	line, _ := decoder.InputPos()
	err := decoder.DecodeElement((*plain)(n), &start)
	n.Line = line
	return err
}

// ParseCamt parses a CAMT.053 document and returns the entries of its
// statements. All of them must be for the same account.
func ParseCamt(reader io.Reader) ([]Ntry, error) {
	var doc Document
	if err := xml.NewDecoder(reader).Decode(&doc); err != nil {
		return nil, err
	}
	if len(doc.BkToCstmrStmt.Stmt) == 0 {
		return nil, errors.New("no CAMT.053 statement found")
	}

	var entries []Ntry
	var account string
	for _, stmt := range doc.BkToCstmrStmt.Stmt {
		if len(stmt.Ntry) == 0 {
			continue
		}
		// Accounts in several currencies can share an IBAN
		stmtAccount := strings.Join(strings.Fields(stmt.Acct.Id.IBAN+" "+stmt.Acct.Id.Othr+" "+stmt.Acct.Ccy), " ")
		if len(entries) > 0 && stmtAccount != account {
			return nil, fmt.Errorf("statements for more than one account: %q and %q", account, stmtAccount)
		}
		account = stmtAccount

		for _, entry := range stmt.Ntry {
			entry.Acct = stmt.Acct
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// Status returns the status of the entry, which is empty if it has none.
func (n Ntry) Status() string {
	return strings.TrimSpace(n.Sts.Value + n.Sts.Cd + n.Sts.Prtry)
}

// Booked returns if the entry is part of the balance of the account.
func (n Ntry) Booked() (bool, error) {
	switch n.Status() {
	case "BOOK", "":
		return true, nil
	case "PDNG", "INFO", "FUTR":
		return false, nil
	}
	return false, errors.New("invalid status")
}

// dateLayouts are the forms of an XML date and time. The time zone is optional
// in both of them.
var dateLayouts = []string{"2006-01-02", "2006-01-02Z07:00", time.RFC3339, "2006-01-02T15:04:05"}

// Date returns the day the entry was booked, as the bank wrote it.
func (n Ntry) Date() (time.Time, error) {
	value := strings.TrimSpace(n.BookgDt.Dt + n.BookgDt.DtTm)
	for _, layout := range dateLayouts {
		if date, err := time.Parse(layout, value); err == nil {
			return date, nil
		}
	}
	return time.Time{}, errors.New("invalid date")
}

// The sign is in CdtDbtInd, and the decimal separator is always a point.
var camtAmount = regexp.MustCompile(`^\+?(\d+\.?\d*|\.\d+)$`)

// Amount returns the change of the account the statement is for. That is also
// the case for a reversal: a returned payment is a credit.
func (n Ntry) Amount() (decimal.Decimal, error) {
	value := strings.TrimSpace(n.Amt.Value)
	if !camtAmount.MatchString(value) {
		return decimal.Zero, fmt.Errorf("unable to read Amt %q", n.Amt.Value)
	}
	amount, err := decimal.NewFromString(strings.TrimPrefix(value, "+"))
	if err != nil {
		return decimal.Zero, fmt.Errorf("unable to read Amt %q", n.Amt.Value)
	}
	if n.Amt.Ccy != "" && n.Acct.Ccy != "" && n.Amt.Ccy != strings.TrimSpace(n.Acct.Ccy) {
		return decimal.Zero, fmt.Errorf("Amt is in %s, but the account is in %s", n.Amt.Ccy, n.Acct.Ccy)
	}
	switch strings.TrimSpace(n.CdtDbtInd) {
	case "CRDT":
		return amount, nil
	case "DBIT":
		return amount.Neg(), nil
	}
	return decimal.Zero, fmt.Errorf("unable to read CdtDbtInd %q", n.CdtDbtInd)
}

// Payee returns the name of the other party, or else the first description
// that is not blank. An entry without a payee can not be read back by ledger.
func (n Ntry) Payee() string {
	var details []TxDtls
	for _, dtls := range n.NtryDtls {
		details = append(details, dtls.TxDtls...)
	}

	// An entry can be the total of several transactions
	var name string
	for i, tx := range details {
		other := n.otherParty(tx.RltdPties)
		if i > 0 && other != name {
			name = ""
			break
		}
		name = other
	}
	candidates := []string{name, n.AddtlNtryInf}
	if len(details) == 1 {
		candidates = append(candidates, strings.Join(details[0].Ustrd, " "))
	}
	for _, payee := range append(candidates, n.Reference()) {
		if payee = singleLine(payee); payee != "" {
			return payee
		}
	}
	return "unknown"
}

// otherParty returns the name of the debtor for money received, and of the
// creditor for money paid. In a reversal they are those of the original
// transaction. Not all banks mark a returned payment as a reversal, so the
// owner of the account is never the other party if there is a choice.
func (n Ntry) otherParty(parties RltdPties) string {
	received := strings.TrimSpace(n.CdtDbtInd) == "CRDT"
	if reversal := strings.TrimSpace(n.RvslInd); reversal == "true" || reversal == "1" {
		received = !received
	}
	other, own := parties.Cdtr.name(), parties.Dbtr.name()
	if received {
		other, own = own, other
	}
	if own != "" && other != "" && strings.EqualFold(other, n.Acct.Ownr.name()) {
		return own
	}
	return other
}

// Reference returns the bank's own code for the type of transaction.
func (n Ntry) Reference() string {
	return singleLine(n.BkTxCd.Prtry.Cd)
}

// singleLine returns s without line breaks, which would end the payee or the
// comment. It is empty if s is blank.
func singleLine(s string) string {
	if strings.ContainsAny(s, "\r\n") || strings.TrimSpace(s) == "" {
		return strings.Join(strings.Fields(s), " ")
	}
	return s
}
