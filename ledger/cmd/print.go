package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/howeyc/ledger"
	"github.com/howeyc/ledger/decimal"
	"github.com/howeyc/ledger/ledger/cmd/internal/fastcolor"
	date "github.com/joyt/godate"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const (
	transactionDateFormat = "2006/01/02"
	newLine               = "\n"
)

func formatDate(p []byte, t time.Time) {
	y, m, d := t.Date()
	p[0] = byte(y/1000) + '0'
	p[1] = byte((y/100)%10) + '0'
	p[2] = byte((y/10)%10) + '0'
	p[3] = byte(y%10) + '0'
	p[4] = byte('/')
	p[5] = byte(m/10) + '0'
	p[6] = byte(m%10) + '0'
	p[7] = byte('/')
	p[8] = byte(d/10) + '0'
	p[9] = byte(d%10) + '0'
}

var startString, endString string
var columnWidth, transactionDepth int
var showEmptyAccounts bool
var columnWide bool
var period string
var payeeFilter string
var spaceStr string

func cliTransactions(cmd *cobra.Command) ([]*ledger.Transaction, error) {
	if columnWidth == 80 && columnWide {
		columnWidth = 132
		fd := int(os.Stdout.Fd())
		if term.IsTerminal(fd) {
			tw, _, err := term.GetSize(fd)
			if err == nil {
				columnWidth = tw
			}
		}
	}

	filterByDate := cmd.Flags().Changed("begin-date") || cmd.Flags().Changed("end-date")
	filterByPayee := cmd.Flags().Changed("payee")

	var generalLedger []*ledger.Transaction
	var parseError error
	if ledgerFilePath == "-" {
		generalLedger, parseError = ledger.ParseLedger(os.Stdin)
	} else {
		generalLedger, parseError = ledger.ParseLedgerFile(ledgerFilePath)
	}
	if parseError != nil {
		return nil, parseError
	}

	slices.SortStableFunc(generalLedger, func(a, b *ledger.Transaction) int {
		return a.Date.Compare(b.Date)
	})

	// Only use start/end if specified as arguments
	if filterByDate {
		parsedStartDate, tstartErr := date.Parse(startString)
		parsedEndDate, tendErr := date.Parse(endString)

		if tstartErr != nil || tendErr != nil {
			return nil, errors.New("unable to parse start or end date string argument")
		}

		// include end dates' transactions too
		parsedEndDate = parsedEndDate.Add(time.Second)

		generalLedger = ledger.TransactionsInDateRange(generalLedger, parsedStartDate, parsedEndDate)
	}

	if filterByPayee {
		origLedger := generalLedger
		generalLedger = make([]*ledger.Transaction, 0)
		for _, trans := range origLedger {
			if strings.Contains(trans.Payee, payeeFilter) {
				generalLedger = append(generalLedger, trans)
			}
		}
	}

	return generalLedger, nil
}

// printCmd represents the print command
var printCmd = &cobra.Command{
	Use:   "print [account-substring-filter]...",
	Short: "Print transactions in ledger file format",
	Run: func(cmd *cobra.Command, args []string) {
		generalLedger, err := cliTransactions(cmd)
		if err != nil {
			log.Fatalln(err)
		}

		PrintLedger(generalLedger, args, columnWidth)
	},
}

func init() {
	rootCmd.AddCommand(printCmd)

	var startDate, endDate time.Time
	startDate = time.Date(1970, 1, 1, 0, 0, 0, 0, time.Local)
	endDate = time.Now().Add(1<<63 - 1)
	printCmd.Flags().StringVarP(&startString, "begin-date", "b", startDate.Format(transactionDateFormat), "Begin date of transaction processing.")
	printCmd.Flags().StringVarP(&endString, "end-date", "e", endDate.Format(transactionDateFormat), "End date of transaction processing.")
	printCmd.Flags().StringVar(&payeeFilter, "payee", "", "Filter output to payees that contain this string.")
	printCmd.Flags().IntVar(&columnWidth, "columns", 80, "Set a column width for output.")
	printCmd.Flags().BoolVar(&columnWide, "wide", false, "Wide output (use terminal width).")
}

// PrintBalances prints out account balances formatted to a window set to a width of columns.
// Only shows accounts with names less than or equal to the given depth.
func PrintBalances(accountList []*ledger.Account, printZeroBalances bool, depth, columns int) {
	printBalances(accountList, nil, false, printZeroBalances, depth, columns)
}

// changeWidth is the width of the change column of a balance report.
const changeWidth = 10

// formatChange returns the change from previous to current as a percentage of previous.
//
// The sign follows the size of the balance, so income going from -100 to -150 is
// +50.0%. The result is empty if there is no meaningful percentage: previous is
// zero, or the balance changed sign.
func formatChange(previous, current decimal.Decimal) string {
	if previous.IsZero() || previous.Sign() == -current.Sign() {
		return ""
	}
	prev, _ := previous.Float64()
	diff, _ := current.Sub(previous).Float64()

	change := fmt.Sprintf("(%+.1f%%)", diff/prev*100)
	if change == "(-0.0%)" {
		return "(+0.0%)"
	}
	if len(change) > changeWidth {
		return "(>+9999%)"
	}
	return change
}

// amountWidth returns the width of the column for amounts from smallest to largest.
// It is 10, or more if an amount needs it: a cut amount reads as another amount.
func amountWidth(smallest, largest decimal.Decimal) int {
	return max(10, len(smallest.StringFixedBank()), len(largest.StringFixedBank()))
}

// printBalances prints out account balances, optionally with a column for the change from the previous balances.
func printBalances(accountList, previousList []*ledger.Account, printChange, printZeroBalances bool, depth, columns int) {
	overallBalance := decimal.Zero
	var smallest, largest decimal.Decimal
	shown := make([]*ledger.Account, 0, len(accountList))
	for _, account := range accountList {
		accDepth := strings.Count(account.Name, ":") + 1
		if accDepth == 1 {
			overallBalance = overallBalance.Add(account.Balance)
		}
		if (printZeroBalances || account.Balance.Sign() != 0) && (depth < 0 || accDepth <= depth) {
			smallest, largest = min(smallest, account.Balance), max(largest, account.Balance)
			shown = append(shown, account)
		}
	}
	balWidth := amountWidth(min(smallest, overallBalance), max(largest, overallBalance))

	// Calculate widths: at least 10 columns for balance, 10 for change if used, rest for accountname
	minColumns := balWidth + 2
	if printChange {
		minColumns += changeWidth + 1
	}
	if columns < minColumns {
		columns = minColumns
		fmt.Fprintf(os.Stderr, "warning: `columns` too small, setting to %d\n", columns)
	}
	accWidth := columns - minColumns + 1

	previousOverall := decimal.Zero
	previousBalances := make(map[string]decimal.Decimal, len(previousList))
	for _, account := range previousList {
		previousBalances[account.Name] = account.Balance
		if !strings.Contains(account.Name, ":") {
			previousOverall = previousOverall.Add(account.Balance)
		}
	}

	colorNeg := fastcolor.FgRed
	colorAccount := fastcolor.FgBlue
	colorReset := fastcolor.Reset

	var amtBuf [24]byte

	buf := bufio.NewWriter(os.Stdout)
	writeChange := func(previous, current decimal.Decimal) {
		if !printChange {
			return
		}
		if change := formatChange(previous, current); change != "" {
			buf.WriteString(" ")
			colorReset.WriteStringFixed(buf, change, changeWidth, true)
		}
	}
	for _, account := range shown {
		n := account.Balance.FixedBank(amtBuf[:])
		outBalanceString := unsafe.String(unsafe.SliceData(amtBuf[n:]), 24-n)
		amtColor := colorReset
		if account.Balance.Sign() < 0 {
			amtColor = colorNeg
		}
		colorAccount.WriteStringFixed(buf, account.Name, accWidth, false)
		buf.WriteString(" ")
		amtColor.WriteStringFixed(buf, outBalanceString, balWidth, true)
		writeChange(previousBalances[account.Name], account.Balance)
		buf.WriteString(newLine)
	}
	fmt.Fprintln(buf, strings.Repeat("-", columns))
	n := overallBalance.FixedBank(amtBuf[:])
	outBalanceString := unsafe.String(unsafe.SliceData(amtBuf[n:]), 24-n)
	amtColor := colorReset
	if overallBalance.Sign() < 0 {
		amtColor = colorNeg
	}
	colorAccount.WriteStringFixed(buf, "", accWidth, false)
	buf.WriteString(" ")
	amtColor.WriteStringFixed(buf, outBalanceString, balWidth, true)
	writeChange(previousOverall, overallBalance)
	buf.WriteString(newLine)
	buf.Flush()
}

// WriteTransaction writes a transaction formatted to fit in specified column width.
//
// Amounts are not rounded: the output has to balance when it is read as a ledger file.
func WriteTransaction(w io.StringWriter, trans *ledger.Transaction, columns int) {
	// At least the 4 spaces before an account name
	if minSpaces := max(columns, 4); len(spaceStr) < minSpaces {
		spaceStr = strings.Repeat(" ", minSpaces)
	}

	for _, c := range trans.Comments {
		w.WriteString(c)
		w.WriteString(newLine)
	}

	// Print accounts sorted by name
	slices.SortFunc(trans.AccountChanges, func(a, b ledger.Account) int {
		return strings.Compare(a.Name, b.Name)
	})

	var amtBuf [24]byte

	var dateBuf [10]byte
	formatDate(dateBuf[:], trans.Date)
	dateString := unsafe.String(unsafe.SliceData(dateBuf[:]), 10)
	w.WriteString(dateString)
	w.WriteString(spaceStr[:1])
	w.WriteString(trans.Payee)
	if len(trans.PayeeComment) > 0 {
		spaceCount := max(columns-10-utf8.RuneCountInString(trans.Payee), 1)
		w.WriteString(spaceStr[:spaceCount])
		w.WriteString(trans.PayeeComment)
	}
	w.WriteString(newLine)
	for _, accChange := range trans.AccountChanges {
		n := accChange.Balance.Exact(amtBuf[:])
		outBalanceString := unsafe.String(unsafe.SliceData(amtBuf[n:]), 24-n)
		spaceCount := max(columns-4-utf8.RuneCountInString(accChange.Name)-utf8.RuneCountInString(outBalanceString), 1)
		w.WriteString(spaceStr[:4])
		w.WriteString(accChange.Name)
		w.WriteString(spaceStr[:spaceCount])
		w.WriteString(outBalanceString)
		if len(accChange.Comment) > 0 {
			w.WriteString(spaceStr[:1])
			w.WriteString(accChange.Comment)
		}
		w.WriteString(newLine)
	}
	w.WriteString(newLine)
}

// PrintLedger prints all transactions as a formatted ledger file.
func PrintLedger(generalLedger []*ledger.Transaction, filterArr []string, columns int) {
	buf := bufio.NewWriter(os.Stdout)
	for _, trans := range generalLedger {
		inFilter := len(filterArr) == 0
		for _, accChange := range trans.AccountChanges {
			for _, filter := range filterArr {
				if strings.Contains(accChange.Name, filter) {
					inFilter = true
				}
			}
		}
		if inFilter {
			WriteTransaction(buf, trans, columns)
		}
	}
	buf.Flush()
}

// PrintRegister prints each transaction that matches the given filters.
func PrintRegister(generalLedger []*ledger.Transaction, filterArr []string, columns int) {
	inFilter := func(name string) bool {
		for _, filter := range filterArr {
			if strings.Contains(name, filter) {
				return true
			}
		}
		return len(filterArr) == 0
	}

	var runningBalance, smallest, largest, smallestRunning, largestRunning decimal.Decimal
	for _, trans := range generalLedger {
		for _, accChange := range trans.AccountChanges {
			if inFilter(accChange.Name) {
				runningBalance = runningBalance.Add(accChange.Balance)
				smallest, largest = min(smallest, accChange.Balance), max(largest, accChange.Balance)
				smallestRunning, largestRunning = min(smallestRunning, runningBalance), max(largestRunning, runningBalance)
			}
		}
	}
	balWidth := amountWidth(smallest, largest)
	runWidth := amountWidth(smallestRunning, largestRunning)

	// Calculate widths for variable-length part of output
	// 10-width date and at least 10 for account-change and running-total
	// 4 spaces
	fixedWidth := 10 + balWidth + runWidth + (4 * 1)
	if columns < fixedWidth+1 {
		columns = fixedWidth + 1
		fmt.Fprintf(os.Stderr, "warning: `columns` too small, setting to %d\n", columns)
	}
	remainingWidth := columns - fixedWidth
	col1width := remainingWidth / 3
	col2width := remainingWidth - col1width

	colorNeg := fastcolor.FgRed
	colorPayee := fastcolor.Bold
	colorAccount := fastcolor.FgBlue
	colorReset := fastcolor.Reset

	var amtBuf [24]byte
	var dateBuf [10]byte

	buf := bufio.NewWriter(os.Stdout)
	runningBalance = decimal.Zero
	for _, trans := range generalLedger {
		for _, accChange := range trans.AccountChanges {
			if inFilter(accChange.Name) {
				runningBalance = runningBalance.Add(accChange.Balance)

				balamtColor := colorReset
				if accChange.Balance.Sign() < 0 {
					balamtColor = colorNeg
				}
				runamtColor := colorReset
				if runningBalance.Sign() < 0 {
					runamtColor = colorNeg
				}

				formatDate(dateBuf[:], trans.Date)
				buf.Write(dateBuf[:])
				buf.WriteString(" ")
				colorPayee.WriteStringFixed(buf, trans.Payee, col1width, false)
				buf.WriteString(" ")
				colorAccount.WriteStringFixed(buf, accChange.Name, col2width, false)
				buf.WriteString(" ")
				n := accChange.Balance.FixedBank(amtBuf[:])
				outBalanceString := unsafe.String(unsafe.SliceData(amtBuf[n:]), 24-n)
				balamtColor.WriteStringFixed(buf, outBalanceString, balWidth, true)
				buf.WriteString(" ")
				n = runningBalance.FixedBank(amtBuf[:])
				outRunningBalanceString := unsafe.String(unsafe.SliceData(amtBuf[n:]), 24-n)
				runamtColor.WriteStringFixed(buf, outRunningBalanceString, runWidth, true)
				buf.WriteString(newLine)
			}
		}
	}
	buf.Flush()
}
