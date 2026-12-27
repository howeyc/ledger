package ledger

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/alfredxing/calc/compute"
	"github.com/howeyc/ledger/decimal"
	date "github.com/joyt/godate"
)

// ParseLedgerFile parses a ledger file and returns a list of Transactions.
func ParseLedgerFile(filename string) (generalLedger []*Transaction, err error) {
	ifile, ierr := os.Open(filename)
	if ierr != nil {
		return nil, ierr
	}
	defer ifile.Close()
	var mu sync.Mutex
	parseLedger(filename, ifile, func(t []*Transaction, e error) (stop bool) {
		if e != nil {
			err = e
			stop = true
			return
		}

		mu.Lock()
		generalLedger = append(generalLedger, t...)
		mu.Unlock()
		return
	})

	return
}

// ParseLedger parses a ledger file and returns a list of Transactions.
func ParseLedger(ledgerReader io.Reader) (generalLedger []*Transaction, err error) {
	parseLedger("", ledgerReader, func(t []*Transaction, e error) (stop bool) {
		if e != nil {
			err = e
			stop = true
			return
		}

		generalLedger = append(generalLedger, t...)
		return
	})

	return
}

// ParseLedgerAsync parses a ledger file and returns a Transaction and error channels .
func ParseLedgerAsync(ledgerReader io.Reader) (c chan *Transaction, e chan error) {
	c = make(chan *Transaction)
	e = make(chan error)

	go func() {
		parseLedger("", ledgerReader, func(tlist []*Transaction, err error) (stop bool) {
			if err != nil {
				e <- err
			} else {
				for _, t := range tlist {
					c <- t
				}
			}
			return
		})

		e <- nil
		close(c)
		close(e)
	}()
	return c, e
}

type parser struct {
	scanner *linescanner

	comments   []string
	dateLayout string

	strPrevDate string
	prevDateErr error
	prevDate    time.Time

	transactions []Transaction
	ctIdx        int
	postings     []Account
	cpIdx        int
}

const preAllocSize = 100000
const preAllocWarn = 10

func (p *parser) init() {
	p.transactions = make([]Transaction, preAllocSize)
	p.postings = make([]Account, preAllocSize*3)
	p.ctIdx = 0
	p.cpIdx = 0
}

func (p *parser) grow() {
	if len(p.transactions)-p.ctIdx < preAllocWarn ||
		len(p.postings)-p.cpIdx < (preAllocWarn*3) {
		p.init()
	}
}

// growPostings replaces a full buffer of postings by an empty one, and moves the
// postings that the current transaction already has there.
func (p *parser) growPostings(current int) {
	postings := make([]Account, max(preAllocSize*3, 2*current))
	copy(postings, p.postings[p.cpIdx:p.cpIdx+current])
	p.postings = postings
	p.cpIdx = 0
}

func parseLedger(filename string, ledgerReader io.Reader, callback func(t []*Transaction, err error) (stop bool)) (stop bool) {
	var lp parser
	lp.init()
	lp.scanner = newLineScanner(filename, ledgerReader)

	var tlist []*Transaction

	for lp.scanner.Scan() {
		// remove heading and tailing space from the line
		trimmedLine := strings.TrimSpace(lp.scanner.Text())

		var currentComment string
		// handle comments
		if commentIdx := strings.Index(trimmedLine, ";"); commentIdx >= 0 {
			currentComment = trimmedLine[commentIdx:]
			trimmedLine = trimmedLine[:commentIdx]
			trimmedLine = strings.TrimSpace(trimmedLine)
		}

		// Skip empty lines
		if len(trimmedLine) == 0 {
			if len(currentComment) > 0 {
				lp.comments = append(lp.comments, currentComment)
			}
			continue
		}

		before, after, split := strings.Cut(trimmedLine, " ")
		if !split {
			if callback(nil, fmt.Errorf("%s:%d: unable to parse transaction: %w", lp.scanner.Name(), lp.scanner.LineNumber(),
				fmt.Errorf("unable to parse payee line: %s", trimmedLine))) {
				return true
			}
			if len(currentComment) > 0 {
				lp.comments = append(lp.comments, currentComment)
			}
			continue
		}
		switch before {
		case "account":
			lp.skipAccount()
		case "include":
			paths, _ := filepath.Glob(filepath.Join(filepath.Dir(lp.scanner.Name()), after))
			if len(paths) < 1 {
				callback(nil, fmt.Errorf("%s:%d: unable to include file(%s): %w", lp.scanner.Name(), lp.scanner.LineNumber(), after, errors.New("not found")))
				return true
			}
			var wg sync.WaitGroup
			for _, incpath := range paths {
				wg.Add(1)
				go func(ipath string) {
					ifile, _ := os.Open(ipath)
					defer ifile.Close()
					if parseLedger(ipath, ifile, callback) {
						stop = true
					}
					wg.Done()
				}(incpath)
			}
			wg.Wait()
			if stop {
				return stop
			}
		default:
			trans, transErr := lp.parseTransaction(before, after, currentComment)
			if transErr != nil {
				if callback(nil, fmt.Errorf("%s:%d: unable to parse transaction: %w", lp.scanner.Name(), lp.scanner.LineNumber(), transErr)) {
					return true
				}
				continue
			}
			tlist = append(tlist, trans)
		}
	}
	// The rest of the file was not read, so this is not the whole ledger
	if scanErr := lp.scanner.Err(); scanErr != nil {
		if callback(nil, fmt.Errorf("%s:%d: unable to read ledger: %w", lp.scanner.Name(), lp.scanner.LineNumber()+1, scanErr)) {
			return true
		}
	}
	callback(tlist, nil)
	return false
}

func (lp *parser) skipAccount() {
	for lp.scanner.Scan() {
		// Read until blank line (ignore all sub-directives)
		if len(strings.TrimSpace(lp.scanner.Text())) == 0 {
			return
		}
	}
}

func (lp *parser) parseDate(dateString string) (transDate time.Time, err error) {
	// seen before, skip parse
	if lp.strPrevDate == dateString {
		return lp.prevDate, lp.prevDateErr
	}

	// try current date layout
	transDate, err = time.Parse(lp.dateLayout, dateString)
	if err != nil {
		// try to find new date layout
		transDate, lp.dateLayout, err = date.ParseAndGetLayout(dateString)
		if err != nil {
			err = fmt.Errorf("unable to parse date(%s): %w", dateString, err)
		}
	}

	// maybe next date is same
	lp.strPrevDate = dateString
	lp.prevDate = transDate
	lp.prevDateErr = err

	return
}

// maxAmount is the limit for the whole part of an amount, the same as for a plain number.
const maxAmount = math.MaxInt64 / 1000

// evaluateAmount calculates an amount written as an expression in parentheses.
func evaluateAmount(expr string) (decimal.Decimal, error) {
	inner, closed := strings.CutSuffix(strings.TrimPrefix(expr, "("), ")")
	if !closed {
		return decimal.Zero, fmt.Errorf("unable to evaluate amount %q: expression does not end with a parenthesis", expr)
	}
	f, err := compute.Evaluate(inner)
	if err != nil {
		return decimal.Zero, fmt.Errorf("unable to evaluate amount %q: %w", expr, err)
	}
	if math.IsNaN(f) || math.Abs(f) >= maxAmount {
		return decimal.Zero, fmt.Errorf("unable to evaluate amount %q: result out of range", expr)
	}
	return decimal.NewFromFloat(f), nil
}

func (lp *parser) parseTransaction(dateString, payeeString, payeeComment string) (trans *Transaction, err error) {
	transDate, derr := lp.parseDate(dateString)
	if derr != nil {
		return nil, derr
	}

	transBal := decimal.Zero
	var numEmpty int
	var emptyAccIndex int
	var accIndex int
	var amountErr error

	for lp.scanner.Scan() {
		trimmedLine := strings.TrimRightFunc(lp.scanner.Text(), unicode.IsSpace)

		var currentComment string
		// handle comments
		if commentIdx := strings.Index(trimmedLine, ";"); commentIdx >= 0 {
			currentComment = trimmedLine[commentIdx:]
			trimmedLine = trimmedLine[:commentIdx]
			trimmedLine = strings.TrimSpace(trimmedLine)
			if len(trimmedLine) == 0 {
				lp.comments = append(lp.comments, currentComment)
				continue
			}
		}

		if len(trimmedLine) == 0 {
			break
		}

		if lp.cpIdx+accIndex == len(lp.postings) {
			lp.growPostings(accIndex)
		}

		// a transaction with an error can leave its postings behind
		lp.postings[lp.cpIdx+accIndex] = Account{Comment: currentComment}

		empty := true
		if iSpace := strings.LastIndexFunc(trimmedLine, unicode.IsSpace); iSpace >= 0 {
			if decbal, derr := decimal.NewFromString(trimmedLine[iSpace+1:]); derr == nil {
				lp.postings[lp.cpIdx+accIndex].Name = strings.TrimSpace(trimmedLine[:iSpace])
				lp.postings[lp.cpIdx+accIndex].Balance = decbal
				empty = false
			} else if iParen := strings.Index(trimmedLine, "("); iParen >= 0 {
				expr := trimmedLine[iParen:]
				if decbal, derr := evaluateAmount(expr); derr == nil {
					lp.postings[lp.cpIdx+accIndex].Name = strings.TrimSpace(trimmedLine[:iParen])
					lp.postings[lp.cpIdx+accIndex].Balance = decbal
					empty = false
				} else if strings.ContainsAny(expr, "0123456789") {
					if amountErr == nil {
						amountErr = derr
					}
				} else {
					// parentheses without a number belong to the account name
					lp.postings[lp.cpIdx+accIndex].Name = strings.TrimSpace(trimmedLine)
				}
			} else {
				lp.postings[lp.cpIdx+accIndex].Name = strings.TrimSpace(trimmedLine)
			}
		} else {
			lp.postings[lp.cpIdx+accIndex].Name = strings.TrimSpace(trimmedLine)
		}

		if empty {
			numEmpty++
			emptyAccIndex = accIndex
		}
		transBal = transBal.Add(lp.postings[lp.cpIdx+accIndex].Balance)
		accIndex++
	}

	if amountErr != nil {
		return nil, amountErr
	}

	if accIndex < 2 {
		err = errors.New("need at least two postings")
		return
	}

	if !transBal.IsZero() {
		switch numEmpty {
		case 0:
			return nil, errors.New("unable to balance transaction: no empty account to place extra balance")
		case 1:
			// If there is a single empty account, then it is obvious where to
			// place the remaining balance.
			lp.postings[lp.cpIdx+emptyAccIndex].Balance = transBal.Neg()
		default:
			return nil, errors.New("unable to balance transaction: more than one account empty")
		}
	}

	// Amounts are printed with two decimals, and have to balance there as well.
	if cents := centsBalance(lp.postings[lp.cpIdx : lp.cpIdx+accIndex]); !cents.IsZero() {
		return nil, fmt.Errorf("unable to balance transaction: amounts rounded to two decimals add up to %s, not zero", cents.StringFixedBank())
	}

	lp.transactions[lp.ctIdx].Payee = payeeString
	lp.transactions[lp.ctIdx].Date = transDate
	lp.transactions[lp.ctIdx].PayeeComment = payeeComment
	lp.transactions[lp.ctIdx].AccountChanges = lp.postings[lp.cpIdx : lp.cpIdx+accIndex]
	lp.transactions[lp.ctIdx].Comments = lp.comments

	trans = &lp.transactions[lp.ctIdx]

	lp.comments = nil
	lp.cpIdx += accIndex
	lp.ctIdx++

	lp.grow()

	return
}

// centsBalance adds up the balances of postings, each rounded to two decimals.
func centsBalance(postings []Account) (sum decimal.Decimal) {
	for i := range postings {
		sum = sum.Add(postings[i].Balance.RoundBank())
	}
	return sum
}
