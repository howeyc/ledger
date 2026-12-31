package cmd

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/howeyc/ledger"
	"github.com/howeyc/ledger/decimal"
	"github.com/howeyc/ledger/ledger/cmd/internal/import/camt"
	"github.com/howeyc/ledger/ledger/cmd/internal/import/qfx"
	"github.com/jbrukh/bayesian"
	"github.com/spf13/cobra"
)

var (
	ErrNoMatchingAccount = errors.New("Unable to find matching account.")
)

var csvDateFormat string
var negateAmount bool
var allowMatching bool
var fieldDelimiter string
var scaleFactor float64

func trainClassifier(generalLedger []*ledger.Transaction, matchingAccount string) *bayesian.Classifier {
	allAccounts := ledger.GetBalances(generalLedger, []string{})
	classes := make([]bayesian.Class, len(allAccounts))
	for i, bal := range allAccounts {
		classes[i] = bayesian.Class(bal.Name)
	}
	classifier := bayesian.NewClassifier(classes...)
	for _, tran := range generalLedger {
		payeeWords := strings.Fields(tran.Payee)
		// learn accounts names (except matchingAccount) for transactions where matchingAccount is present
		learnName := false
		for _, accChange := range tran.AccountChanges {
			if accChange.Name == matchingAccount {
				learnName = true
				break
			}
		}
		if learnName {
			for _, accChange := range tran.AccountChanges {
				if accChange.Name != matchingAccount {
					classifier.Learn(payeeWords, bayesian.Class(accChange.Name))
				}
			}
		}
	}

	return classifier
}

func predictAccount(classifier *bayesian.Classifier, inputPayeeWords []string) string {
	// Classify into expense account

	// Find the highest and second highest scores
	highScore1 := math.Inf(-1)
	highScore2 := math.Inf(-1)
	matchIdx := 0
	scores, _, _ := classifier.LogScores(inputPayeeWords)
	for j, score := range scores {
		if score > highScore1 {
			highScore2 = highScore1
			highScore1 = score
			matchIdx = j
		} else if score > highScore2 {
			highScore2 = score
		}
	}
	// If the difference between the highest and second highest scores is greater than 10
	// then it indicates that highscore is a high confidence match
	if highScore1-highScore2 > 10 {
		return string(classifier.Classes[matchIdx])
	} else {
		return "unknown:unknown"
	}
}

func findMatchingAccount(generalLedger []*ledger.Transaction, accountSubstring string) (string, error) {
	var matchingAccount string
	matchingAccounts := ledger.GetBalances(generalLedger, []string{accountSubstring})
	if len(matchingAccounts) < 1 {
		return "", ErrNoMatchingAccount
	}
	for _, m := range matchingAccounts {
		if strings.EqualFold(m.Name, accountSubstring) {
			matchingAccount = m.Name
			break
		}
	}
	if matchingAccount == "" {
		matchingAccount = matchingAccounts[len(matchingAccounts)-1].Name
	}

	return matchingAccount, nil
}

// maxCSVProblems is how many unreadable rows are listed. With a wrong date
// format it is all of them.
const maxCSVProblems = 10

// csvAmount matches a number with an optional currency sign, and a sign or
// parentheses around it. Commas must separate groups of three digits, and a
// single one needs a decimal point after it: "1,250" can also be 1.25.
var csvAmount = regexp.MustCompile(`^([-+(]?) *\p{Sc}? *([-+(]?) *` +
	`(\d+\.?\d*|\.\d+|\d{1,3}(?:,\d{3})+\.\d+|\d{1,3}(?:,\d{3}){2,}) *([-)]?)$`)

var errCSVAmount = errors.New("invalid amount")

// parseCSVAmount reads an amount as banks write them. Empty and "-" are zero.
func parseCSVAmount(s string) (decimal.Decimal, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" {
		return decimal.Zero, nil
	}
	m := csvAmount.FindStringSubmatch(s)
	if m == nil {
		return decimal.Zero, errCSVAmount
	}
	amount, err := decimal.NewFromString(strings.ReplaceAll(m[3], ",", ""))
	switch m[1] + m[2] + m[4] {
	case "", "+":
		return amount, err
	case "-", "()":
		return amount.Neg(), err
	}
	return decimal.Zero, errCSVAmount
}

func importCSV(accountSubstring, csvFileName string) {
	decScale := decimal.NewFromFloat(scaleFactor)

	csvFileReader, err := os.Open(csvFileName)
	if err != nil {
		fmt.Println("CSV: ", err)
		return
	}
	defer csvFileReader.Close()

	generalLedger, parseError := ledger.ParseLedgerFile(ledgerFilePath)
	if parseError != nil {
		fmt.Printf("%s:%s\n", ledgerFilePath, parseError.Error())
		return
	}

	matchingAccount, err := findMatchingAccount(generalLedger, accountSubstring)
	if err != nil {
		fmt.Println(err)
		return
	}

	// A UTF-8 byte order mark is not part of the first field
	csvBuf := bufio.NewReader(csvFileReader)
	if start, _ := csvBuf.Peek(3); string(start) == "\ufeff" {
		csvBuf.Discard(3)
	}

	csvReader := csv.NewReader(csvBuf)
	csvReader.Comma, _ = utf8.DecodeRuneInString(fieldDelimiter)
	var csvRecords [][]string
	var csvLines []int // line in the file where each record starts
	for {
		record, cerr := csvReader.Read()
		if cerr == io.EOF {
			break
		}
		if cerr != nil {
			fmt.Println("CSV parse error:", cerr.Error())
			return
		}
		line, _ := csvReader.FieldPos(0)
		csvRecords = append(csvRecords, record)
		csvLines = append(csvLines, line)
	}
	if len(csvRecords) == 0 {
		fmt.Println("Unable to find columns required from header field names.")
		return
	}

	classifier := trainClassifier(generalLedger, matchingAccount)

	// Find columns from header
	var dateColumn, payeeColumn, amountColumn, commentColumn int
	dateColumn, payeeColumn, amountColumn, commentColumn = -1, -1, -1, -1
	for fieldIndex, fieldName := range csvRecords[0] {
		fieldName = strings.ToLower(fieldName)
		if strings.Contains(fieldName, "date") {
			dateColumn = fieldIndex
		} else if strings.Contains(fieldName, "description") {
			payeeColumn = fieldIndex
		} else if strings.Contains(fieldName, "payee") {
			payeeColumn = fieldIndex
		} else if strings.Contains(fieldName, "amount") {
			amountColumn = fieldIndex
		} else if strings.Contains(fieldName, "expense") {
			amountColumn = fieldIndex
		} else if strings.Contains(fieldName, "note") {
			commentColumn = fieldIndex
		} else if strings.Contains(fieldName, "comment") {
			commentColumn = fieldIndex
		}
	}

	if dateColumn < 0 || payeeColumn < 0 || amountColumn < 0 {
		fmt.Println("Unable to find columns required from header field names.")
		return
	}

	expenseAccount := ledger.Account{Name: "unknown:unknown", Balance: decimal.Zero}
	csvAccount := ledger.Account{Name: matchingAccount, Balance: decimal.Zero}
	var transactions []*ledger.Transaction
	var problems []string
	for i, record := range csvRecords[1:] {
		inputPayeeWords := strings.Fields(record[payeeColumn])
		csvDate, derr := time.Parse(csvDateFormat, record[dateColumn])
		if derr != nil {
			problems = append(problems, fmt.Sprintf("%s:%d: unable to read %s %q with date format %q",
				csvFileName, csvLines[i+1], csvRecords[0][dateColumn], record[dateColumn], csvDateFormat))
			continue
		}
		if allowMatching || !existingTransaction(generalLedger, csvDate, record[payeeColumn]) {
			expenseAccount.Name = predictAccount(classifier, inputPayeeWords)

			amount, aerr := parseCSVAmount(record[amountColumn])
			if aerr != nil {
				problems = append(problems, fmt.Sprintf("%s:%d: unable to read %s %q",
					csvFileName, csvLines[i+1], csvRecords[0][amountColumn], record[amountColumn]))
				continue
			}
			expenseAccount.Balance = amount

			// Negate amount if required
			if negateAmount {
				expenseAccount.Balance = expenseAccount.Balance.Neg()
			}

			// Apply scale
			expenseAccount.Balance = expenseAccount.Balance.Mul(decScale)

			// Csv amount is the negative of the expense amount
			csvAccount.Balance = expenseAccount.Balance.Neg()

			// Create valid transaction for print in ledger format
			trans := &ledger.Transaction{Date: csvDate, Payee: record[payeeColumn]}
			trans.AccountChanges = []ledger.Account{csvAccount, expenseAccount}

			// Comment
			if commentColumn >= 0 && record[commentColumn] != "" {
				trans.Comments = []string{";" + record[commentColumn]}
			}
			transactions = append(transactions, trans)
		}
	}

	// All or nothing, a partial import is easy to miss
	if len(problems) > 0 {
		for _, problem := range problems[:min(len(problems), maxCSVProblems)] {
			fmt.Fprintln(os.Stderr, problem)
		}
		log.Fatalf("nothing imported, unable to read %d of %d rows", len(problems), len(csvRecords)-1)
	}

	for _, trans := range transactions {
		WriteTransaction(os.Stdout, trans, 80)
	}
}

func importCamt(accountSubstring, camtFileName string) {
	decScale := decimal.NewFromFloat(scaleFactor)

	fileReader, err := os.Open(camtFileName)
	if err != nil {
		fmt.Println("CAMT: ", err, camtFileName)
		return
	}
	defer fileReader.Close()

	generalLedger, parseError := ledger.ParseLedgerFile(ledgerFilePath)
	if parseError != nil {
		fmt.Printf("%s:%s\n", ledgerFilePath, parseError.Error())
		return
	}

	matchingAccount, err := findMatchingAccount(generalLedger, accountSubstring)
	if err != nil {
		fmt.Println(err)
		return
	}

	classifier := trainClassifier(generalLedger, matchingAccount)

	entries, err := camt.ParseCamt(fileReader)
	if err != nil {
		log.Fatalf("%s: unable to read statement: %s", camtFileName, err)
	}

	expenseAccount := ledger.Account{Name: "unknown:unknown", Balance: decimal.Zero}
	camtAccount := ledger.Account{Name: matchingAccount, Balance: decimal.Zero}
	var transactions []*ledger.Transaction
	var problems []string
	var notBooked int
	for _, entry := range entries {
		booked, err := entry.Booked()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s:%d: unable to read Sts %q", camtFileName, entry.Line, entry.Status()))
			continue
		}
		if !booked {
			notBooked++
			continue
		}

		dateTime, err := entry.Date()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s:%d: unable to read BookgDt %q",
				camtFileName, entry.Line, entry.BookgDt.Dt+entry.BookgDt.DtTm))
			continue
		}

		amount, err := entry.Amount()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s:%d: %s", camtFileName, entry.Line, err))
			continue
		}

		payee := entry.Payee()
		inputPayeeWords := strings.Fields(payee)

		expenseAccount.Name = predictAccount(classifier, inputPayeeWords)

		// The amount is the change of the account the statement is for
		camtAccount.Balance = amount.Mul(decScale)

		// Expense side is the opposite of the account
		expenseAccount.Balance = camtAccount.Balance.Neg()

		// Create valid transaction for print in ledger format
		trans := &ledger.Transaction{Date: dateTime, Payee: payee}
		trans.AccountChanges = []ledger.Account{camtAccount, expenseAccount}

		// Comment
		if reference := entry.Reference(); reference != "" {
			trans.Comments = []string{";" + reference}
		}
		transactions = append(transactions, trans)
	}

	// All or nothing, a partial import is easy to miss
	if len(problems) > 0 {
		for _, problem := range problems[:min(len(problems), maxCSVProblems)] {
			fmt.Fprintln(os.Stderr, problem)
		}
		log.Fatalf("nothing imported, unable to read %d of %d entries", len(problems), len(entries))
	}

	for _, trans := range transactions {
		WriteTransaction(os.Stdout, trans, 80)
	}
	if notBooked > 0 {
		log.Printf("left out %d of %d entries that are not booked", notBooked, len(entries))
	}
}

func importQFX(accountSubstring, qfxFileName string) {
	decScale := decimal.NewFromFloat(scaleFactor)

	fileReader, err := os.Open(qfxFileName)
	if err != nil {
		fmt.Println("QFX: ", err, qfxFileName)
		return
	}
	defer fileReader.Close()

	generalLedger, parseError := ledger.ParseLedgerFile(ledgerFilePath)
	if parseError != nil {
		fmt.Printf("%s:%s\n", ledgerFilePath, parseError.Error())
		return
	}

	matchingAccount, err := findMatchingAccount(generalLedger, accountSubstring)
	if err != nil {
		fmt.Println(err)
		return
	}

	classifier := trainClassifier(generalLedger, matchingAccount)

	entries, err := qfx.ParseQFX(fileReader)
	if err != nil {
		log.Fatalf("%s: unable to read statement: %s", qfxFileName, err)
	}

	expenseAccount := ledger.Account{Name: "unknown:unknown", Balance: decimal.Zero}
	qfxAccount := ledger.Account{Name: matchingAccount, Balance: decimal.Zero}
	var transactions []*ledger.Transaction
	var problems []string
	for _, entry := range entries {
		dateTime, err := entry.Date()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s:%d: unable to read DTPOSTED %q", qfxFileName, entry.Line, entry.DtPosted))
			continue
		}

		amount, err := entry.Amount()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s:%d: unable to read TRNAMT %q", qfxFileName, entry.Line, entry.TrnAmt))
			continue
		}

		payee := entry.Payee()
		inputPayeeWords := strings.Fields(payee)

		expenseAccount.Name = predictAccount(classifier, inputPayeeWords)

		// TRNAMT is the change of the account the statement is for
		qfxAccount.Balance = amount.Mul(decScale)

		// Expense side is the opposite of the account
		expenseAccount.Balance = qfxAccount.Balance.Neg()

		// Create valid transaction for print in ledger format
		trans := &ledger.Transaction{Date: dateTime, Payee: payee}
		trans.AccountChanges = []ledger.Account{qfxAccount, expenseAccount}

		// Comment with FITID if present
		if entry.FitID != "" {
			trans.Comments = []string{";" + entry.FitID}
		}
		transactions = append(transactions, trans)
	}

	// All or nothing, a partial import is easy to miss
	if len(problems) > 0 {
		for _, problem := range problems[:min(len(problems), maxCSVProblems)] {
			fmt.Fprintln(os.Stderr, problem)
		}
		log.Fatalf("nothing imported, unable to read %d of %d transactions", len(problems), len(entries))
	}

	for _, trans := range transactions {
		WriteTransaction(os.Stdout, trans, 80)
	}
}

// importCmd represents the import command
var importCmd = &cobra.Command{
	Use:   "import <account-substring> <file.csv>",
	Args:  cobra.ExactArgs(2),
	Short: "Import transactions from camt(xml)/csv/qfx/ofx to ledger format",
	Run: func(_ *cobra.Command, args []string) {
		accountSubstring := args[0]
		fileName := args[1]

		lower := strings.ToLower(fileName)
		if strings.HasSuffix(lower, ".xml") {
			importCamt(accountSubstring, fileName)
		} else if strings.HasSuffix(lower, ".qfx") || strings.HasSuffix(lower, ".ofx") {
			importQFX(accountSubstring, fileName)
		} else {
			importCSV(accountSubstring, fileName)
		}

	},
}

func init() {
	rootCmd.AddCommand(importCmd)

	importCmd.Flags().BoolVar(&negateAmount, "neg", false, "Negate amount column value.")
	importCmd.Flags().BoolVar(&allowMatching, "allow-matching", false, "Have output include imported transactions that\nmatch existing ledger transactions.")
	importCmd.Flags().Float64Var(&scaleFactor, "scale", 1.0, "Scale factor to multiply against every imported amount.")
	importCmd.Flags().StringVar(&csvDateFormat, "date-format", "01/02/2006", "Date format.")
	importCmd.Flags().StringVar(&fieldDelimiter, "delimiter", ",", "Field delimiter.")
}

func existingTransaction(generalLedger []*ledger.Transaction, transDate time.Time, payee string) bool {
	for _, trans := range generalLedger {
		if trans.Date == transDate && strings.TrimSpace(trans.Payee) == strings.TrimSpace(payee) {
			return true
		}
	}
	return false
}
