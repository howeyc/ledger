package cmd

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/howeyc/ledger"
)

func TestAddTransactionAfterLastPosting(t *testing.T) {
	ledgerFile := filepath.Join(t.TempDir(), "test.ledger")
	journal := "2026/03/01 Rent\n    Expenses:Rent    500.00\n    Assets:Bank\n"
	if err := os.WriteFile(ledgerFile, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}

	oldFile := ledgerFilePath
	defer func() { ledgerFilePath = oldFile }()
	ledgerFilePath = ledgerFile

	form := url.Values{
		"transactionDate":     {"2026-03-05"},
		"transactionPayee":    {"Groceries"},
		"transactionAccount1": {"Expenses:Food"},
		"transactionAmount1":  {"42.10"},
		"transactionAccount2": {"Assets:Bank"},
	}
	req := httptest.NewRequest("POST", "/addtrans", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	addTransactionPostHandler(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}

	trans, err := ledger.ParseLedgerFile(ledgerFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(trans) != 2 {
		t.Fatalf("got %d transactions, want 2", len(trans))
	}
}
