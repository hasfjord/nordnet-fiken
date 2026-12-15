package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"nordnet-fiken/fiken"
	"nordnet-fiken/nordnet"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kelseyhightower/envconfig"
	"github.com/shopspring/decimal"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Config struct {
	TransactionsCSVFilename    string `envconfig:"TRANSACTIONS_CSV_FILENAME" default:"../../data/transactions-and-notes-export.csv"`
	AccountMappingsCSVFilename string `envconfig:"ACCOUNT_MAPPINGS_CSV_FILENAME" default:"../../data/account-mappings.csv"`
	Fiken                      fiken.Config
}

func main() {
	ctx, done := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := realMain(ctx)
	done()
	if err != nil && !errors.Is(err, context.Canceled) && status.Code(err) != codes.Canceled {
		logrus.Fatal(err)
	} else {
		logrus.Info("script completed gracefully")
	}
}

func realMain(ctx context.Context) error {
	dryRun := false
	// Parse env vars
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		_ = envconfig.Usage("", &cfg)
		return err
	}

	// Open the CSV file
	file, err := os.Open(cfg.TransactionsCSVFilename)
	if err != nil {
		return fmt.Errorf("failed to open CSV file: %w", err)
	}
	defer file.Close()

	// Parse the Nordnet CSV file
	trades, err := nordnet.MustParseTransactionsCSV(file)
	if err != nil {
		return fmt.Errorf("failed to parse transactions CSV: %w", err)
	}
	logrus.Infof("Parsed %d trades from CSV", len(trades))

	accountMappingFile, err := os.Open(cfg.AccountMappingsCSVFilename)
	if err != nil {
		return fmt.Errorf("failed to open account mappings CSV file: %w", err)
	}
	defer accountMappingFile.Close()

	accountMappings, err := fiken.ParseAccountMappingsCSV(accountMappingFile)
	if err != nil {
		return fmt.Errorf("failed to parse account mappings CSV: %w", err)
	}
	logrus.Infof("Parsed %d account mappings from CSV", len(accountMappings))

	fikenClient := fiken.NewFikenClient(cfg.Fiken, http.DefaultClient)
	fikenAccounts, err := fikenClient.GetAccounts(ctx)
	if err != nil {
		return fmt.Errorf("failed to get Fiken accounts: %w", err)
	}

	fikenJournalEntries, err := fikenClient.GetJournalEntries(ctx)
	if err != nil {
		return fmt.Errorf("failed to get journal entries: %w", err)
	}

outerLoop:
	for _, trade := range trades {
		// look up the account mapping for the trade's ISIN if it has one
		accountMapping, exists := accountMappings[trade.ISIN]
		if !exists && trade.ISIN != "" {
			return fmt.Errorf("no account mapping found for ticker:%s(%s)", trade.Ticker, trade.ISIN)
		}
		VPSAccountID := accountMapping.FikenVPSAccountID
		assetAccountID := accountMapping.FikenAssetAccountID
		dividendAccountID := accountMapping.DividendAccountID
		taxAccountID := accountMapping.TaxAccountID

		var newJournalEntry fiken.JournalEntry
		switch trade.Type {
		case "KJØPT":
			description := fmt.Sprintf("Kjøp av %s(%s)", trade.Ticker, trade.ISIN)
			newJournalEntry = NewJournalEntry(description, trade.Date, trade.Price, assetAccountID, VPSAccountID)
		case "SOLGT":
			description := fmt.Sprintf("Salg av %s(%s)", trade.Ticker, trade.ISIN)
			newJournalEntry = NewJournalEntry(description, trade.Date, trade.Price, VPSAccountID, assetAccountID)
		case "UTBYTTE":
			description := fmt.Sprintf("Utbytte fra %s(%s)", trade.Ticker, trade.ISIN)
			newJournalEntry = NewJournalEntry(description, trade.Date, trade.Price, VPSAccountID, dividendAccountID)
		case "KUPONGSKATT":
			description := fmt.Sprintf("Kildeskatt for %s(%s)", trade.Ticker, trade.ISIN)
			newJournalEntry = NewJournalEntry(description, trade.Date, trade.Price, taxAccountID, VPSAccountID)
		default:
			logrus.Infof("Skipping trade with type %s", trade.Type)
			continue
		}

		// Check if the accounts exists in fiken:
		if _, exists := fikenAccounts[assetAccountID]; !exists {
			return fmt.Errorf("the credit account %s does not exsist in fiken", assetAccountID)
		}
		if _, exists := fikenAccounts[VPSAccountID]; !exists {
			return fmt.Errorf("the debit account %s does not exist in fiken", VPSAccountID)
		}
		if _, exists := fikenAccounts[dividendAccountID]; !exists {
			return fmt.Errorf("the dividend account %s does not exist in fiken", dividendAccountID)
		}
		if _, exists := fikenAccounts[taxAccountID]; !exists {
			return fmt.Errorf("the tax account %s does not exist in fiken", taxAccountID)
		}

		for _, existingEntry := range fikenJournalEntries {
			if newJournalEntry.IsEquivalent(existingEntry) {
				logrus.Infof("Skipping duplicate journal entry for trade %s %s", trade.Type, trade.Ticker)
				continue outerLoop
			}
		}
		logrus.Infof("Creating new journal entry for trade %s %s", trade.Type, trade.Ticker)

		if !dryRun {
			err := fikenClient.CreateJournalEntry(ctx, newJournalEntry)
			if err != nil {
				return fmt.Errorf("failed to create journal entry for trade %s %s: %w", trade.Type, trade.Ticker, err)
			}
		}

	}
	return nil
}

func decimalToCents(d decimal.Decimal) int {
	cents := d.Mul(decimal.NewFromInt(100))
	return int(cents.IntPart())
}

func NewJournalEntry(description string, date time.Time, price decimal.Decimal, creditAccount string, debitAccount string) fiken.JournalEntry {
	return fiken.JournalEntry{
		Description: description,
		Date:        date.Format("2006-01-02"),
		Lines: []fiken.JournalLine{
			{
				Amount:        decimalToCents(price),
				CreditAccount: creditAccount,
				DebitAccount:  debitAccount,
			},
		},
	}
}
