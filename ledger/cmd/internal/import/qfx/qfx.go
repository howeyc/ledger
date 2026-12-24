package qfx

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/howeyc/ledger/decimal"
)

// StmtTrn is a statement transaction, with the values as they are in the file.
type StmtTrn struct {
	TrnType  string
	DtPosted string
	TrnAmt   string
	FitID    string
	Name     string // from PAYEE if there is no NAME
	Memo     string

	Line int // line in the file where the transaction starts
}

// ParseQFX parses a QFX/OFX document, SGML (1.x) or XML (2.x), and returns the
// transactions of its bank and credit card statements. All of them must be for
// the same account.
func ParseQFX(reader io.Reader) ([]StmtTrn, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	root, err := parseTree(data)
	if err != nil {
		return nil, err
	}

	statements := root.find("OFX", "BANKMSGSRSV1", "STMTTRNRS", "STMTRS")
	statements = append(statements, root.find("OFX", "CREDITCARDMSGSRSV1", "CCSTMTTRNRS", "CCSTMTRS")...)
	if len(statements) == 0 {
		return nil, errors.New("no bank or credit card statement found")
	}

	var entries []StmtTrn
	var account string
	for _, statement := range statements {
		transactions := statement.find("BANKTRANLIST", "STMTTRN")
		if len(transactions) == 0 {
			continue
		}
		statementAccount := accountOf(statement)
		if len(entries) > 0 && statementAccount != account {
			return nil, fmt.Errorf("statements for more than one account: %s and %s", account, statementAccount)
		}
		account = statementAccount

		for _, trn := range transactions {
			entry := StmtTrn{
				TrnType:  trn.value("TRNTYPE"),
				DtPosted: trn.value("DTPOSTED"),
				TrnAmt:   trn.value("TRNAMT"),
				FitID:    trn.value("FITID"),
				Name:     trn.value("NAME"),
				Memo:     trn.value("MEMO"),
				Line:     trn.line,
			}
			if entry.Name == "" {
				for _, payee := range trn.find("PAYEE") {
					entry.Name = payee.value("NAME")
				}
			}
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// accountOf returns the values that identify the account of a statement.
func accountOf(statement *node) string {
	var id []string
	for _, from := range append(statement.find("BANKACCTFROM"), statement.find("CCACCTFROM")...) {
		for _, name := range []string{"BANKID", "ACCTID", "ACCTTYPE"} {
			if value := strings.TrimSpace(from.value(name)); value != "" {
				id = append(id, value)
			}
		}
	}
	return strings.Join(id, " ")
}

// Date returns the day the transaction was posted. DTPOSTED is YYYYMMDD, and
// can go on with a time and a time zone. The day is used as the bank wrote it.
func (t StmtTrn) Date() (time.Time, error) {
	date := strings.TrimSpace(t.DtPosted)
	if len(date) > 8 {
		date = date[:8]
	}
	return time.Parse("20060102", date)
}

// ofxAmount matches a number with a decimal point or comma. OFX does not allow
// thousands separators, but "1,250" is more likely to have one than to be 1.25.
var ofxAmount = regexp.MustCompile(`^[-+]?(\d+\.?\d*|\.\d+|\d*,\d{1,2})$`)

// Amount returns the change of the account the statement is for.
func (t StmtTrn) Amount() (decimal.Decimal, error) {
	amount := strings.TrimSpace(t.TrnAmt)
	if !ofxAmount.MatchString(amount) {
		return decimal.Zero, errors.New("invalid amount")
	}
	return decimal.NewFromString(strings.Replace(strings.TrimPrefix(amount, "+"), ",", ".", 1))
}

// Payee returns the first of memo, name and transaction type that is not
// blank. A transaction without a payee can not be read back by ledger.
func (t StmtTrn) Payee() string {
	for _, payee := range []string{t.Memo, t.Name, t.TrnType} {
		if strings.TrimSpace(payee) != "" {
			return payee
		}
	}
	return "unknown"
}
