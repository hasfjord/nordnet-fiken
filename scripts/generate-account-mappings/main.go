package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"nordnet-fiken/nordnet"
	"os"
	"os/signal"
	"syscall"

	"github.com/kelseyhightower/envconfig"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Config struct {
	AccountMappingsCSVFilename string `envconfig:"ACCOUNT_MAPPINGS_CSV_FILENAME" default:"account-mappings.csv"`
	TransactionsCSVFilename    string `envconfig:"TRANSACTIONS_CSV_FILENAME" default:"transactions-and-notes-export.csv"`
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
	// Parse env vars
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		_ = envconfig.Usage("", &cfg)
		return fmt.Errorf("failed to process config: %w", err)
	}

	file, err := os.Open(cfg.TransactionsCSVFilename)
	if err != nil {
		return fmt.Errorf("failed to open CSV file: %w", err)
	}

	trades, err := nordnet.MustParseTransactionsCSV(file)
	if err != nil {
		return fmt.Errorf("failed to parse transactions CSV: %w", err)
	}
	logrus.Infof("Parsed %d trades from CSV", len(trades))

	accountMappingCSV, err := os.Create(cfg.AccountMappingsCSVFilename)
	if err != nil {
		return fmt.Errorf("failed to create account mappings CSV file: %w", err)
	}
	defer accountMappingCSV.Close()

	seenMappings := make(map[string]bool)
	csvWriter := csv.NewWriter(accountMappingCSV)
	defer csvWriter.Flush()
	// Write the header row
	err = csvWriter.Write([]string{"Ticker", "ISIN", "FikenCreditAccountID", "FikenDebitAccountID"})
	if err != nil {
		return fmt.Errorf("failed to write header row: %w", err)
	}

	for _, trade := range trades {
		if trade.Type == "KJØPT" || trade.Type == "SOLGT" || trade.Type == "UTBYTTE" {
			if _, exists := seenMappings[trade.ISIN]; exists {
				// Skip if we have already seen this ISIN
				continue
			}
			seenMappings[trade.ISIN] = true

			// Prompt for credit and debit account IDs for the trade
			print("Enter Fiken credit account ID for ticker: ", trade.Ticker, " (", trade.ISIN, "): ")
			creditAccountID := ""
			_, err := fmt.Scanln(&creditAccountID)
			if err != nil {
				return fmt.Errorf("failed to read credit account ID: %w", err)
			}

			print("Enter Fiken debit account ID for ticker: ", trade.Ticker, " (", trade.ISIN, "): ")
			debitAccountID := ""
			_, err = fmt.Scanln(&debitAccountID)
			if err != nil {
				return fmt.Errorf("failed to read debit account ID: %w", err)
			}
			err = csvWriter.Write([]string{
				trade.Ticker,
				trade.ISIN,
				creditAccountID,
				debitAccountID,
			})
			if err != nil {
				return fmt.Errorf("failed to write to CSV: %w", err)
			}
		}
	}
	return nil
}
