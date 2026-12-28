package cmd

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/howeyc/ledger"
)

func quickviewHandler(w http.ResponseWriter, r *http.Request) {
	if len(quickviewConfigData.Accounts) < 1 {
		http.Redirect(w, r, "/accounts", http.StatusFound)
		return
	}

	t, err := loadTemplates("templates/template.quickview.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	trans, terr := getTransactions()
	if terr != nil {
		http.Error(w, terr.Error(), 500)
		return
	}

	var pData pageData
	pData.Init()
	pData.Transactions = trans

	includeNames := make(map[string]bool)
	for _, qvc := range quickviewConfigData.Accounts {
		includeNames[qvc.Name] = true
	}

	balances := ledger.GetBalances(trans, []string{})
	for _, bal := range balances {
		if includeNames[bal.Name] {
			pData.Accounts = append(pData.Accounts, bal)
		}
	}

	err = t.Execute(w, pData)
	if err != nil {
		http.Error(w, err.Error(), 500)
	}
}

func addTransactionPostHandler(w http.ResponseWriter, r *http.Request) {
	/* Another web site must not add transactions through the user's browser */
	if err := http.NewCrossOriginProtection().Check(r); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	strDate := r.FormValue("transactionDate")
	strPayee := r.FormValue("transactionPayee")

	/* A field is one line. More lines could end the transaction and start an "include" */
	for _, values := range r.Form {
		if strings.ContainsAny(strings.Join(values, ""), "\r\n") {
			http.Error(w, "line breaks are not allowed", http.StatusBadRequest)
			return
		}
	}

	var accountLines []string
	for i := 1; i < 20; i++ {
		strAcc := r.FormValue(fmt.Sprintf("transactionAccount%d", i))
		strAmt := r.FormValue(fmt.Sprintf("transactionAmount%d", i))
		if strings.TrimSpace(strAcc) != "" {
			strAmt = amountInCents(strAmt)
		}
		accountLines = append(accountLines, strings.Trim(fmt.Sprintf("%s          %s", strAcc, strAmt), " \t"))
	}

	date, _ := time.Parse(time.DateOnly, strDate)

	var tbuf bytes.Buffer
	fmt.Fprintln(&tbuf, date.Format("2006/01/02"), strPayee)
	for _, accLine := range accountLines {
		// Not only spaces and tabs: any line that is blank for the parser ends the transaction
		if strings.TrimSpace(accLine) != "" {
			fmt.Fprintf(&tbuf, "    %s", accLine)
			fmt.Fprintln(&tbuf, "")
		}
	}

	/* Check valid transaction is created */
	trans, perr := ledger.ParseLedger(&tbuf)
	if perr != nil {
		http.Error(w, perr.Error(), 500)
		return
	}

	/* Check it can be read back as it will be written */
	var out strings.Builder
	for _, t := range trans {
		WriteTransaction(&out, t, 80)
	}
	if _, err := ledger.ParseLedger(strings.NewReader(out.String())); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	f, err := os.OpenFile(ledgerFilePath, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	sep, err := transactionSeparator(f)
	if err != nil {
		f.Close()
		http.Error(w, err.Error(), 500)
		return
	}
	f.WriteString(sep + out.String())
	f.Close()

	if _, err := getTransactions(); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	fmt.Fprintf(w, "Transaction added!")
}

// amountInCents rounds an amount of the form to two decimals, the way
// WriteTransaction prints it. What is left over after rounding then goes to the
// account without an amount. Text that is not an amount is returned as it is.
func amountInCents(amount string) string {
	value, comment, hasComment := strings.Cut(amount, ";")
	trans, err := ledger.ParseLedger(strings.NewReader("2006/01/02 Amount\n    Amount  " + value + "\n    Rest\n"))
	if err != nil || len(trans) != 1 {
		return amount
	}
	for _, acc := range trans[0].AccountChanges {
		if acc.Name == "Amount" && !acc.Balance.IsZero() {
			value = acc.Balance.StringFixedBank()
			if hasComment {
				value += " ;" + comment
			}
			return value
		}
	}
	return amount
}

func addQuickTransactionHandler(w http.ResponseWriter, r *http.Request) {
	accountName := r.PathValue("accountName")

	t, err := loadTemplates("templates/template.addtransaction.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	trans, terr := getTransactions()
	if terr != nil {
		http.Error(w, terr.Error(), 500)
		return
	}

	// Recent accounts
	monthsago := time.Now().AddDate(0, -3, 0)
	var atrans []*ledger.Transaction
	for _, tran := range trans {
		includeTrans := false
		if tran.Date.After(monthsago) {
			includeTrans = true
			// Filter by supplied account
			if accountName != "" {
				includeTrans = false
				for _, acc := range tran.AccountChanges {
					if acc.Name == accountName {
						includeTrans = true
					}
				}
			}
		}
		if includeTrans {
			atrans = append(atrans, tran)
		}
	}

	// Child non-zero balance accounts
	balances := ledger.GetBalances(atrans, []string{})
	var abals []*ledger.Account
	for _, bal := range balances {
		accDepth := len(strings.Split(bal.Name, ":"))
		if !bal.Balance.IsZero() && accDepth > 2 {
			abals = append(abals, bal)
		}
	}

	var pData pageData
	pData.Init()
	pData.Accounts = abals
	pData.Transactions = atrans
	pData.AccountNames = []string{accountName}

	err = t.Execute(w, pData)
	if err != nil {
		http.Error(w, err.Error(), 500)
	}
}

func addTransactionHandler(w http.ResponseWriter, _ *http.Request) {
	t, err := loadTemplates("templates/template.addtransaction.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	trans, terr := getTransactions()
	if terr != nil {
		http.Error(w, terr.Error(), 500)
		return
	}
	balances := ledger.GetBalances(trans, []string{})

	var pData pageData
	pData.Init()
	pData.Accounts = balances
	pData.Transactions = trans

	err = t.Execute(w, pData)
	if err != nil {
		http.Error(w, err.Error(), 500)
	}
}

func accountsHandler(w http.ResponseWriter, _ *http.Request) {
	t, err := loadTemplates("templates/template.accounts.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	trans, terr := getTransactions()
	if terr != nil {
		http.Error(w, terr.Error(), 500)
		return
	}

	balances := ledger.GetBalances(trans, []string{})

	var pData pageData
	pData.Init()
	pData.Accounts = balances
	pData.Transactions = trans

	err = t.Execute(w, pData)
	if err != nil {
		http.Error(w, err.Error(), 500)
	}
}

func accountHandler(w http.ResponseWriter, r *http.Request) {
	accountName := r.PathValue("accountName")

	t, err := loadTemplates("templates/template.account.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	trans, terr := getTransactions()
	if terr != nil {
		http.Error(w, terr.Error(), 500)
		return
	}

	var pageTrans []*ledger.Transaction
	for _, tran := range trans {
		for _, accChange := range tran.AccountChanges {
			if inAccount(accChange.Name, accountName) {
				pageTrans = append(pageTrans, &ledger.Transaction{
					Payee:          tran.Payee,
					Date:           tran.Date,
					AccountChanges: []ledger.Account{accChange},
				})
			}
		}
	}

	var pData pageData
	pData.Init()
	pData.Transactions = pageTrans
	pData.AccountNames = []string{accountName}

	err = t.Execute(w, pData)
	if err != nil {
		http.Error(w, err.Error(), 500)
	}
}

// transactionSeparator returns what has to be written to the end of f so
// that a new transaction starts after a blank line. A hand-edited file
// usually ends right after the last posting.
func transactionSeparator(f *os.File) (string, error) {
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	n := min(fi.Size(), 2)
	if n == 0 {
		return "", nil
	}
	tail := make([]byte, n)
	if _, err := f.ReadAt(tail, fi.Size()-n); err != nil {
		return "", err
	}
	switch {
	case string(tail) == "\n\n" || string(tail) == "\n":
		return "", nil
	case tail[n-1] == '\n':
		return "\n", nil
	default:
		return "\n\n", nil
	}
}
