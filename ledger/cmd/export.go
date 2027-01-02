package cmd

import (
	"encoding/csv"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/howeyc/ledger"
	"github.com/spf13/cobra"
)

// PrintCSV prints each transaction that matches the given filters in CSV format
func PrintCSV(generalLedger []*ledger.Transaction, filterArr []string) {
	csvWriter := csv.NewWriter(os.Stdout)
	csvWriter.Comma, _ = utf8.DecodeRuneInString(fieldDelimiter)

	for _, trans := range generalLedger {
		for _, accChange := range trans.AccountChanges {
			inFilter := len(filterArr) == 0
			for _, filter := range filterArr {
				if strings.Contains(accChange.Name, filter) {
					inFilter = true
				}
			}
			if inFilter {
				outBalanceString := accChange.Balance.StringFixedBank()
				record := []string{trans.Date.Format(transactionDateFormat),
					trans.Payee,
					accChange.Name,
					outBalanceString,
				}
				if err := csvWriter.Write(record); err != nil {
					fmt.Fprintf(os.Stderr, "error writing record to CSV: %s", err)
					return
				}
			}
		}
	}

	// Write any buffered data to the underlying writer (standard output).
	csvWriter.Flush()
	if err := csvWriter.Error(); err != nil {
		fmt.Fprintf(os.Stderr, "error flushing CSV buffer: %s", err)
		return
	}
}

// beancountEscaper escapes the characters that are special inside a beancount string
var beancountEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func PrintBeancount(generalLedger []*ledger.Transaction, filterArr []string) {
	// no spaces in account names for beancount
	for i := range generalLedger {
		for j := range generalLedger[i].AccountChanges {
			generalLedger[i].AccountChanges[j].Name = strings.ReplaceAll(generalLedger[i].AccountChanges[j].Name, " ", "-")
			generalLedger[i].AccountChanges[j].Name = strings.ReplaceAll(generalLedger[i].AccountChanges[j].Name, "/", "-")
		}
	}

	// transactions are printed with all their postings, so every account in them needs an open
	transactions := make([]*ledger.Transaction, 0, len(generalLedger))
	for _, trans := range generalLedger {
		inFilter := len(filterArr) == 0
		for _, filter := range filterArr {
			for _, accChange := range trans.AccountChanges {
				if strings.Contains(accChange.Name, filter) {
					inFilter = true
				}
			}
		}
		if inFilter {
			transactions = append(transactions, trans)
		}
	}
	accounts := ledger.GetBalances(transactions, nil)

	var firstDate time.Time
	if len(generalLedger) > 0 {
		firstDate = generalLedger[0].Date
	}
	firstDate = firstDate.Add(time.Hour * -25)

	for _, acc := range accounts {
		if strings.Contains(acc.Name, ":") {
			fmt.Println(firstDate.Format("2006-01-02"), "open", acc.Name)
		}
	}

	for _, trans := range transactions {
		for _, comm := range trans.Comments {
			fmt.Println(comm)
		}
		fmt.Println(trans.Date.Format("2006-01-02"), "*", "\""+beancountEscaper.Replace(trans.Payee)+"\"", trans.PayeeComment)
		for _, acc := range trans.AccountChanges {
			fmt.Println("   ", acc.Name, "        ", acc.Balance.StringFixedBank(), "USD", acc.Comment)
		}
		fmt.Println()
	}
}

var exportType string

// exportCmd represents the export command
var exportCmd = &cobra.Command{
	Aliases: []string{"exp"},
	Use:     "export [account-substring-filter]...",
	Short:   "export to different file type",
	Run: func(cmd *cobra.Command, args []string) {
		generalLedger, err := cliTransactions(cmd)
		if err != nil {
			log.Fatalln(err)
		}
		switch exportType {
		case "csv":
			PrintCSV(generalLedger, args)
		case "beancount":
			PrintBeancount(generalLedger, args)
		default:
			fmt.Fprintln(os.Stderr, "unknown export type specified")
		}
	},
}

func init() {
	rootCmd.AddCommand(exportCmd)

	var startDate, endDate time.Time
	startDate = time.Date(1970, 1, 1, 0, 0, 0, 0, time.Local)
	endDate = time.Now().Add(1<<63 - 1)
	exportCmd.Flags().StringVarP(&startString, "begin-date", "b", startDate.Format(transactionDateFormat), "Begin date of transaction processing.")
	exportCmd.Flags().StringVarP(&endString, "end-date", "e", endDate.Format(transactionDateFormat), "End date of transaction processing.")
	exportCmd.Flags().StringVar(&payeeFilter, "payee", "", "Filter output to payees that contain this string.")
	exportCmd.Flags().StringVar(&fieldDelimiter, "delimiter", ",", "Field delimiter.")
	exportCmd.Flags().StringVar(&exportType, "type", "csv", "Export file type (csv/beancount)")
}
