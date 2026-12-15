package nordnet

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sirupsen/logrus"
	"golang.org/x/text/encoding/unicode"
)

type Trade struct {
	Date           time.Time
	Type           string
	Ticker         string
	ISIN           string
	NumberOfShares decimal.Decimal
	PricePerShare  decimal.Decimal
	TotalFees      decimal.Decimal
	Currency       string
	Price          decimal.Decimal
}

// Nordet transaction CSV file has the following columns:
// Oppgjørsdag	Transaksjonstype	Verdipapir	ISIN	Antall	Kurs	Totale Avgifter	Valuta	Beløp
// The CSV file is encoded in UTF-16 and uses tab as the delimiter.
// This function parses the CSV file and returns a slice of Trade structs.
func MustParseTransactionsCSV(file io.ReadCloser) ([]Trade, error) {
	// decode the file from UTF-16 to UTF-8
	decoded := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Reader(file)
	// Create a CSV reader
	csvReader := csv.NewReader(decoded)
	csvReader.Comma = '\t' // Set the delimiter to tab

	// Read the header row
	headerRecord, err := csvReader.Read()
	if err != nil {
		return nil, fmt.Errorf("failed to read CSV header: %w", err)
	}

	// Create a map to store the header indices
	headers := Headers{}
	for i, header := range headerRecord {
		headers[header] = i
	}

	trades := []Trade{}
	for {
		trade, err := csvReader.Read()
		if err != nil {
			if errors.Is(err, os.ErrClosed) || errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("failed to read CSV: %w", err)
		}

		// Parse the date
		date, err := parseDate(trade[headers.MustGet("Oppgjørsdag")])
		if err != nil {
			return nil, fmt.Errorf("failed to parse date: %w", err)
		}

		// Parse the decimal values
		numberOfShares, err := parseDecimal(trade[headers.MustGet("Antall")])
		if err != nil {
			return nil, fmt.Errorf("failed to parse number of shares: %w", err)
		}
		pricePerShare, err := parseDecimal(trade[headers.MustGet("Kurs")])
		if err != nil {
			return nil, fmt.Errorf("failed to parse price per share: %w", err)
		}
		totalFees, err := parseDecimal(trade[headers.MustGet("Totale Avgifter")])
		if err != nil {
			return nil, fmt.Errorf("failed to parse total fees: %w", err)
		}
		price, err := parseDecimal(trade[headers.MustGet("Beløp")])
		if err != nil {
			return nil, fmt.Errorf("failed to parse price: %w", err)
		}

		trades = append(trades, Trade{
			Date:           date,
			Type:           trade[headers.MustGet("Transaksjonstype")],
			Ticker:         trade[headers.MustGet("Verdipapir")],
			ISIN:           trade[headers.MustGet("ISIN")],
			NumberOfShares: numberOfShares,
			PricePerShare:  pricePerShare,
			TotalFees:      totalFees,
			Currency:       trade[headers.MustGet("Valuta")],
			Price:          price.Abs(), // Ensure the price is always positive to simplify journal entry creation
		})
	}
	return trades, nil
}

func parseDate(dateStr string) (time.Time, error) {
	// Assuming the date format is "2006-01-02"
	date, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		logrus.Errorf("failed to parse date: %v", err)
		return time.Time{}, err
	}
	return date, nil
}

func parseDecimal(decimalStr string) (decimal.Decimal, error) {
	// If the string is empty, return zero value
	if decimalStr == "" {
		return decimal.Zero, nil
	}
	// Replace comma with dot for decimal parsing
	decimalStr = strings.Replace(decimalStr, ",", ".", 1)
	d, err := decimal.NewFromString(decimalStr)
	if err != nil {
		logrus.Errorf("failed to parse decimal: %v", err)
		return decimal.Zero, err
	}
	return d, nil
}

type Headers map[string]int

func (h Headers) MustGet(header string) int {
	index, ok := h[header]
	if !ok {
		panic(fmt.Sprintf("header '%s' not found", header))
	}
	return index
}
