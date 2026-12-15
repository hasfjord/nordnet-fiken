package fiken

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"

	"github.com/shopspring/decimal"
	"github.com/sirupsen/logrus"
)

type Config struct {
	AccessToken string `envconfig:"FIKEN_ACCESS_TOKEN" required:"true"`
	// Optional: Override the base URL for testing purposes
	BaseURL     string `envconfig:"FIKEN_BASE_URL" default:"https://api.fiken.no/api/v2"`
	CompanySlug string `envconfig:"FIKEN_COMPANY_SLUG" required:"true"`
}

type FikenClient struct {
	AccessToken string
	URL         string
	HTTPClient  HTTPClient
	CompanySlug string
}

type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

func NewFikenClient(cfg Config, httpClient HTTPClient) *FikenClient {
	return &FikenClient{
		AccessToken: cfg.AccessToken,
		URL:         cfg.BaseURL,
		HTTPClient:  httpClient,
		CompanySlug: cfg.CompanySlug,
	}
}

type Account struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

func (c *FikenClient) GetAccounts(ctx context.Context) (map[string]string, error) {
	var accounts []Account
	err := c.getPaginated(ctx, "accounts", 100, &accounts)
	if err != nil {
		return nil, fmt.Errorf("failed to get accounts: %w", err)
	}
	accountsMap := make(map[string]string, len(accounts))
	for _, account := range accounts {
		accountsMap[account.Code] = account.Name
	}

	return accountsMap, nil
}

type BankAccount struct {
	BankAccountID     int             `json:"bankAccountId"`
	Name              string          `json:"name"`
	AccountCode       string          `json:"accountCode"`
	BankAccountNumber string          `json:"bankAccountNumber"`
	IBAN              string          `json:"iban"`
	BIC               string          `json:"bic"`
	ForeignService    bool            `json:"foreignService"`
	Type              string          `json:"type"`
	ReconciledBalance decimal.Decimal `json:"reconciledBalance"`
	ReconciledDate    string          `json:"reconciledDate"`
	Inactive          bool            `json:"inactive"`
}

func (c *FikenClient) GetBankAccounts(ctx context.Context) ([]BankAccount, error) {
	var bankAccounts []BankAccount
	err := c.getPaginated(ctx, "bankAccounts", 100, &bankAccounts)
	if err != nil {
		return nil, fmt.Errorf("failed to get bank accounts: %w", err)
	}

	return bankAccounts, nil
}

type ResponseJournalEntry struct {
	JournalEntryID     int                   `json:"journalEntryId"`
	CreatedDate        string                `json:"createdDate"`
	LastModifiedDate   string                `json:"lastModifiedDate"`
	TransactionID      int                   `json:"transactionId"`
	Deleted            bool                  `json:"deleted"`
	TransactionType    string                `json:"transactionType"`
	JournalEntryNumber int                   `json:"journalEntryNumber"`
	Description        string                `json:"description"`
	Date               string                `json:"date"`
	ProjectID          int                   `json:"projectId"`
	Lines              []ResponseJournalLine `json:"lines"`
	Attachments        []interface{}         `json:"attachments"`
}

type ResponseJournalLine struct {
	Amount  int    `json:"amount"`
	Account string `json:"account"`
}

func (c *FikenClient) GetJournalEntries(ctx context.Context) ([]ResponseJournalEntry, error) {
	var journalEntries []ResponseJournalEntry
	err := c.getPaginated(ctx, "journalEntries", 100, &journalEntries)
	if err != nil {
		return nil, fmt.Errorf("failed to get journal entries: %w", err)
	}

	return journalEntries, nil
}

type JournalEntry struct {
	Description string        `json:"description"`
	Date        string        `json:"date"`
	Lines       []JournalLine `json:"lines"`
}

type JournalLine struct {
	Amount        int    `json:"amount"`
	DebitAccount  string `json:"debitAccount"`
	CreditAccount string `json:"creditAccount"`
}

type CreateJournalEntryRequest struct {
	Description    string         `json:"description"`
	Open           bool           `json:"open"`
	JournalEntries []JournalEntry `json:"journalEntries"`
}

func (j JournalEntry) IsEquivalent(other ResponseJournalEntry) bool {
	if j.Date != other.Date {
		return false
	}
	// If any line in the journal entry matches a line in the other journal entry, consider them equivalent
	for _, line := range j.Lines {
		for _, otherLine := range other.Lines {
			if line.Amount == otherLine.Amount && line.DebitAccount == otherLine.Account && line.CreditAccount == otherLine.Account {
				return true
			}
		}
	}
	return !other.Deleted
}

func (c *FikenClient) CreateJournalEntry(ctx context.Context, entry JournalEntry) error {
	req := CreateJournalEntryRequest{
		Description:    entry.Description,
		Open:           true,
		JournalEntries: []JournalEntry{entry},
	}
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("failed to marshal create journal entry request: %w", err)
	}

	url := fmt.Sprintf("%s/companies/%s/generalJournalEntries", c.URL, c.CompanySlug)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create HTTP request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.AccessToken)

	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("failed to execute HTTP request: %w", err)
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusCreated {
		logrus.WithField("responseBody", string(responseBody)).
			WithField("requestBody", string(body)).
			Error("Failed to create journal entry")
		return fmt.Errorf("failed to create journal entry, status code: %d", resp.StatusCode)
	}

	return nil
}

type Transaction struct {
	TransactionID    int                    `json:"transactionId"`
	CreatedDate      string                 `json:"createdDate"`
	LastModifiedDate string                 `json:"lastModifiedDate"`
	Description      string                 `json:"description"`
	Type             string                 `json:"type"`
	Entries          []ResponseJournalEntry `json:"entries"`
	Deleted          bool                   `json:"deleted"`
}

func (t Transaction) IsEqual(other Transaction) bool {
	// if the transaction ID is equal the transaction must be the same:
	if t.TransactionID == other.TransactionID {
		return true
	}
	if t.LastModifiedDate != other.LastModifiedDate {
		return false
	}
	if t.Type != other.Type {
		return false
	}
	if t.Deleted != other.Deleted {
		return false
	}
	if len(t.Entries) != len(other.Entries) {
		return false
	}
	for _, entry := range t.Entries {
		for _, line := range entry.Lines {
			found := false
			for _, otherEntry := range other.Entries {
				for _, otherLine := range otherEntry.Lines {
					if line.Amount == otherLine.Amount && line.Account == otherLine.Account {
						found = true
						break
					}
				}
				if found {
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

func (c *FikenClient) GetTransactions(ctx context.Context) ([]Transaction, error) {
	var transactions []Transaction
	err := c.getPaginated(ctx, "transactions", 100, &transactions)
	if err != nil {
		return nil, fmt.Errorf("failed to get transactions: %w", err)
	}

	return transactions, nil
}

func (c *FikenClient) getPaginated(ctx context.Context, endpoint string, pageSize int, results interface{}) error {
	sliceType := reflect.TypeOf(results).Elem()
	sliceValue := reflect.ValueOf(results).Elem()
	URL := fmt.Sprintf("%s/companies/%s/%s", c.URL, c.CompanySlug, endpoint)

	// Parse the base URL and add query parameters
	baseURL, err := url.Parse(URL)
	if err != nil {
		return fmt.Errorf("failed to parse URL: %w", err)
	}
	params := url.Values{}
	params.Add("pageSize", fmt.Sprintf("%d", pageSize))

	pageNumber := 0
	for {
		// Increment the page number for each request
		params.Set("page", fmt.Sprintf("%d", pageNumber))
		baseURL.RawQuery = params.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL.String(), nil)
		if err != nil {
			return fmt.Errorf("failed to create request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+c.AccessToken)

		resp, err := c.HTTPClient.Do(req)
		if err != nil {
			return fmt.Errorf("failed to make request: %w", err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("failed to read response body: %w", err)
		}
		if resp.StatusCode != http.StatusOK {
			logrus.WithField("body", string(body)).Errorf("unexpected status code: %d", resp.StatusCode)
			return fmt.Errorf("unexpected status code: %d", resp.StatusCode)
		}
		page := reflect.New(sliceType)
		err = json.Unmarshal(body, page.Interface())
		if err != nil {
			logrus.WithField("body", string(body)).Errorf("failed to decode response body: %v", err)
			return fmt.Errorf("failed to decode response body: %w", err)
		}
		pageValue := page.Elem()
		sliceValue.Set(reflect.AppendSlice(sliceValue, pageValue))

		if pageValue.Len() < pageSize {
			break
		}
		pageNumber++
	}
	return nil
}

type AccountMapping struct {
	Ticker              string
	ISIN                string
	FikenAssetAccountID string
	FikenVPSAccountID   string
	DividendAccountID   string
	TaxAccountID        string
}

func ParseAccountMappingsCSV(file io.Reader) (map[string]AccountMapping, error) {
	// Create a CSV reader
	csvReader := csv.NewReader(file)
	csvReader.Comma = ',' // Set the delimiter to comma

	// Read the header row
	headerRecord, err := csvReader.Read()
	if err != nil {
		return nil, fmt.Errorf("failed to read CSV header: %w", err)
	}

	// Create a map to store the header indices
	headers := make(map[string]int)
	for i, header := range headerRecord {
		headers[header] = i
	}

	accountMappings := make(map[string]AccountMapping)
	for {
		record, err := csvReader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("failed to read CSV: %w", err)
		}

		accountMapping := AccountMapping{
			Ticker:              record[headers["Ticker"]],
			ISIN:                record[headers["ISIN"]],
			FikenAssetAccountID: record[headers["FikenAssetAccountID"]],
			FikenVPSAccountID:   record[headers["FikenAccountID"]],
			DividendAccountID:   record[headers["DividendAccountID"]],
			TaxAccountID:        record[headers["TaxAccountID"]],
		}

		accountMappings[accountMapping.ISIN] = accountMapping
	}

	return accountMappings, nil
}
