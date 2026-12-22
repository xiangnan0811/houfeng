package subscriptioncosts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"houfeng/internal/center/incidents"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/subscriptions"
)

var ErrInvalidInput = errors.New("invalid subscription cost input")
var ErrBudgetNotFound = errors.New("subscription budget not found")

type BudgetScopeType string
type BudgetStatus string
type MonthlyBudgetBulkScope string
type ReminderKind string

type ExchangeRateStatus string
type ExchangeRateRefreshStatus string

const (
	BudgetScopeGlobal   BudgetScopeType = "global"
	BudgetScopeProvider BudgetScopeType = "provider"
	BudgetScopeLabel    BudgetScopeType = "label"
	BudgetScopeCategory BudgetScopeType = "category"
	BudgetScopeVPS      BudgetScopeType = "vps"

	BudgetStatusDisabled BudgetStatus = "disabled"
	BudgetStatusOK       BudgetStatus = "ok"
	BudgetStatusWarning  BudgetStatus = "warning"
	BudgetStatusOver     BudgetStatus = "over"
	BudgetStatusUnknown  BudgetStatus = "unknown"

	MonthlyBudgetBulkScopeAllHistory  MonthlyBudgetBulkScope = "all_history"
	MonthlyBudgetBulkScopeRecentYear  MonthlyBudgetBulkScope = "recent_year"
	MonthlyBudgetBulkScopeCurrentYear MonthlyBudgetBulkScope = "current_year"

	ReminderKindRenewal           ReminderKind = "renewal"
	ReminderKindDecisionAttention ReminderKind = "decision_attention"

	StatisticsWindowMonth   = "month"
	StatisticsWindowQuarter = "quarter"
	StatisticsWindowYear    = "year"

	ExchangeRateStatusIdentity ExchangeRateStatus = "identity"
	ExchangeRateStatusFresh    ExchangeRateStatus = "fresh"
	ExchangeRateStatusStale    ExchangeRateStatus = "stale"
	ExchangeRateStatusMissing  ExchangeRateStatus = "missing"

	ExchangeRateRefreshStatusIdle    ExchangeRateRefreshStatus = "idle"
	ExchangeRateRefreshStatusQueued  ExchangeRateRefreshStatus = "queued"
	ExchangeRateRefreshStatusRunning ExchangeRateRefreshStatus = "running"
	ExchangeRateRefreshStatusFailed  ExchangeRateRefreshStatus = "failed"
)

type SettingsRepository interface {
	GetSettings(context.Context) (centersettings.CenterSettings, error)
	MutateSettings(context.Context, centersettings.MutateSettingsFunc) (centersettings.CenterSettings, error)
}

type Repository interface {
	ListCostRows(context.Context, centersettings.SubscriptionCostSettings) ([]CostRow, error)
	ListCostMonthBuckets(context.Context, centersettings.SubscriptionCostSettings, int, time.Time) ([]SeriesPoint, error)
	ListBudgetMonthBuckets(context.Context, centersettings.SubscriptionCostSettings, int, time.Time) ([]SeriesPoint, error)
	ListMissingSubscriptionAssets(context.Context) ([]MissingSubscriptionAsset, error)
	ListBudgets(context.Context, BudgetListFilters) ([]BudgetRecord, error)
	CreateBudget(context.Context, CreateBudgetInput) (BudgetRecord, error)
	PatchBudget(context.Context, PatchBudgetInput) (BudgetRecord, error)
	ListMonthlyBudgets(context.Context) ([]MonthlyBudgetRecord, error)
	UpsertMonthlyBudget(context.Context, UpsertMonthlyBudgetInput) (MonthlyBudgetRecord, error)
	EarliestSubscriptionMonth(context.Context) (*subscriptions.Date, error)
	UpsertMonthlyBudgets(context.Context, []UpsertMonthlyBudgetInput) ([]MonthlyBudgetRecord, error)
	ListActiveExchangeRatePairs(context.Context, centersettings.SubscriptionCostSettings) ([]ExchangeRatePair, error)
	UpsertExchangeRate(context.Context, ExchangeRateUpsert) (ExchangeRateRecord, error)
	ListMissingMonthEndExchangeRates(context.Context, centersettings.SubscriptionCostSettings, int, time.Time) ([]MonthEndExchangeRateRequest, error)
	UpsertMonthEndExchangeRate(context.Context, MonthEndExchangeRateUpsert) error
	ListReminderCandidates(context.Context, centersettings.SubscriptionCostSettings, []int) ([]ReminderCandidate, error)
	TryCreateReminderDelivery(context.Context, ReminderDeliveryInput) (string, bool, error)
	FinalizeReminderDelivery(context.Context, string, ReminderDeliveryUpdate) error
}

type CostRow struct {
	SubscriptionID     string              `json:"subscription_id"`
	VPSID              string              `json:"vps_id"`
	VPSDisplayName     string              `json:"vps_display_name"`
	ProviderID         string              `json:"provider_id"`
	ProviderName       string              `json:"provider_name"`
	DisplayName        string              `json:"display_name"`
	CostCategory       string              `json:"cost_category"`
	Labels             []string            `json:"labels"`
	Price              float64             `json:"price"`
	Currency           string              `json:"currency"`
	MonthlyPrice       float64             `json:"monthly_price"`
	MonthlyPriceBase   *float64            `json:"monthly_price_base"`
	YearlyPriceBase    *float64            `json:"yearly_price_base"`
	BaseCurrency       string              `json:"base_currency"`
	ExchangeRate       *float64            `json:"exchange_rate"`
	ExchangeRateDate   *subscriptions.Date `json:"exchange_rate_date"`
	ExchangeRateStatus ExchangeRateStatus  `json:"exchange_rate_status"`
	RenewAt            *subscriptions.Date `json:"renew_at"`
	NextReminderAt     *time.Time          `json:"next_reminder_at"`
	Status             string              `json:"status"`
	PaymentMethod      string              `json:"payment_method"`
	Country            string              `json:"country"`
	Region             string              `json:"region"`
	LifecycleStatus    string              `json:"lifecycle_status"`
	RenewalDecision    string              `json:"renewal_decision"`
	AutoRenewCheck     string              `json:"auto_renew_check"`
	BudgetStatus       BudgetStatus        `json:"budget_status"`
}

type MissingSubscriptionAsset struct {
	AutoRenewCheck  string `json:"auto_renew_check"`
	VPSID           string `json:"vps_id"`
	DisplayName     string `json:"display_name"`
	ProviderID      string `json:"provider_id,omitempty"`
	ProviderName    string `json:"provider_name"`
	LifecycleStatus string `json:"lifecycle_status"`
	RenewalDecision string `json:"renewal_decision"`
}

type Overview struct {
	CurrentUnknownAmountCount         int                        `json:"current_unknown_amount_count"`
	CurrentMissingRateCount           int                        `json:"current_missing_rate_count"`
	CurrentStaleRateCount             int                        `json:"current_stale_rate_count"`
	ArchivedPotentialCosts            []CostRow                  `json:"archived_potential_costs"`
	ArchivedMissingSubscriptionAssets []MissingSubscriptionAsset `json:"archived_missing_subscription_assets"`
	ArchivedUnknownAmountCount        int                        `json:"archived_unknown_amount_count"`
	ArchivedPotentialMonthlyCost      *float64                   `json:"archived_potential_monthly_cost"`
	SnapshotGeneratedAt               time.Time                  `json:"snapshot_generated_at"`
	BaseCurrency                      string                     `json:"base_currency"`
	TotalMonthlyCost                  float64                    `json:"total_monthly_cost"`
	TotalYearlyCost                   float64                    `json:"total_yearly_cost"`
	ActiveSubscriptionCount           int                        `json:"active_subscription_count"`
	RenewalDue14dCount                int                        `json:"renewal_due_14d_count"`
	RenewalDue30dCount                int                        `json:"renewal_due_30d_count"`
	BudgetRiskCount                   int                        `json:"budget_risk_count"`
	DecisionAttentionCount            int                        `json:"decision_attention_count"`
	MissingSubscriptionVPSCount       int                        `json:"missing_subscription_vps_count"`
	UpcomingRenewals                  []RenewalQueueItem         `json:"upcoming_renewals"`
	OverdueRenewalCount               int                        `json:"overdue_renewal_count"`
	OverdueRenewals                   []RenewalQueueItem         `json:"overdue_renewals"`
	ProviderBreakdown                 []BreakdownItem            `json:"provider_breakdown"`
	CurrencyBreakdown                 []BreakdownItem            `json:"currency_breakdown"`
	CategoryBreakdown                 []BreakdownItem            `json:"category_breakdown"`
	BudgetRisks                       []BudgetRecord             `json:"budget_risks"`
	VPSCosts                          []CostRow                  `json:"vps_costs"`
	MissingSubscriptionAssets         []MissingSubscriptionAsset `json:"missing_subscription_assets"`
}

type Statistics struct {
	Window              string          `json:"window"`
	BaseCurrency        string          `json:"base_currency"`
	TotalMonthlyCost    float64         `json:"total_monthly_cost"`
	TotalYearlyCost     float64         `json:"total_yearly_cost"`
	ProviderBreakdown   []BreakdownItem `json:"provider_breakdown"`
	CurrencyBreakdown   []BreakdownItem `json:"currency_breakdown"`
	CategoryBreakdown   []BreakdownItem `json:"category_breakdown"`
	PaymentBreakdown    []BreakdownItem `json:"payment_breakdown"`
	RegionBreakdown     []BreakdownItem `json:"region_breakdown"`
	CostMonthBuckets    []SeriesPoint   `json:"cost_month_buckets"`
	RenewalMonthBuckets []SeriesPoint   `json:"renewal_month_buckets"`
	BudgetStatuses      []BudgetRecord  `json:"budget_statuses"`
}

type RenewalQueueItem struct {
	SubscriptionID     string              `json:"subscription_id"`
	VPSID              string              `json:"vps_id"`
	VPSDisplayName     string              `json:"vps_display_name"`
	DisplayName        string              `json:"display_name"`
	ProviderName       string              `json:"provider_name"`
	RenewAt            *subscriptions.Date `json:"renew_at"`
	MonthlyPriceBase   *float64            `json:"monthly_price_base"`
	YearlyPriceBase    *float64            `json:"yearly_price_base"`
	BaseCurrency       string              `json:"base_currency"`
	Currency           string              `json:"currency"`
	RenewalDecision    string              `json:"renewal_decision"`
	LifecycleStatus    string              `json:"lifecycle_status"`
	ExchangeRateStatus ExchangeRateStatus  `json:"exchange_rate_status"`
}

type BreakdownItem struct {
	Key               string  `json:"key"`
	Label             string  `json:"label"`
	MonthlyCost       float64 `json:"monthly_cost"`
	YearlyCost        float64 `json:"yearly_cost"`
	SubscriptionCount int     `json:"subscription_count"`
}

type SeriesPoint struct {
	Bucket           string   `json:"bucket"`
	MonthlyCost      float64  `json:"monthly_cost"`
	RenewalCount     int      `json:"renewal_count"`
	BudgetLimit      *float64 `json:"budget_limit,omitempty"`
	BudgetCurrency   string   `json:"budget_currency,omitempty"`
	BudgetWarningPct int      `json:"budget_warning_pct,omitempty"`
	DataInsufficient bool     `json:"data_insufficient"`
	// RateEstimated 表示该月有非基准币种订阅在当月末之前没有汇率记录，按此后最早的汇率记录估算。
	// 汇率缓存同一 rate_date 刷新会覆盖 fetched_at，所以它不保证当时确实从未取得过汇率。
	RateEstimated bool `json:"rate_estimated"`
}

type MonthlyBudgetRecord struct {
	BudgetMonth  subscriptions.Date `json:"budget_month"`
	BaseCurrency string             `json:"base_currency"`
	MonthlyLimit float64            `json:"monthly_limit"`
	WarningPct   int                `json:"warning_pct"`
	Note         string             `json:"note"`
	CreatedAt    time.Time          `json:"created_at"`
	UpdatedAt    time.Time          `json:"updated_at"`
}

type UpsertMonthlyBudgetInput struct {
	BudgetMonth  subscriptions.Date `json:"budget_month"`
	BaseCurrency string             `json:"base_currency"`
	MonthlyLimit float64            `json:"monthly_limit"`
	WarningPct   int                `json:"warning_pct"`
	Note         string             `json:"note"`
}

type BulkUpsertMonthlyBudgetInput struct {
	Scope        MonthlyBudgetBulkScope `json:"scope"`
	BaseCurrency string                 `json:"base_currency"`
	MonthlyLimit float64                `json:"monthly_limit"`
	WarningPct   int                    `json:"warning_pct"`
	Note         string                 `json:"note"`
}

type BulkUpsertMonthlyBudgetResult struct {
	Scope      MonthlyBudgetBulkScope `json:"scope"`
	StartMonth subscriptions.Date     `json:"start_month"`
	EndMonth   subscriptions.Date     `json:"end_month"`
	Records    []MonthlyBudgetRecord  `json:"records"`
}

type BudgetRecord struct {
	BudgetID            string       `json:"budget_id"`
	ScopeType           string       `json:"scope_type"`
	ScopeID             string       `json:"scope_id"`
	Name                string       `json:"name"`
	BaseCurrency        string       `json:"base_currency"`
	MonthlyLimit        *float64     `json:"monthly_limit"`
	YearlyLimit         *float64     `json:"yearly_limit"`
	WarningPct          int          `json:"warning_pct"`
	Enabled             bool         `json:"enabled"`
	Note                string       `json:"note"`
	CurrentMonthlySpend *float64     `json:"current_monthly_spend"`
	CurrentYearlySpend  *float64     `json:"current_yearly_spend"`
	Status              BudgetStatus `json:"status"`
	CreatedAt           time.Time    `json:"created_at"`
	UpdatedAt           time.Time    `json:"updated_at"`
}

type BudgetListFilters struct {
	ScopeType string
	ScopeID   string
	Enabled   *bool
}

type CreateBudgetInput struct {
	ScopeType    string   `json:"scope_type"`
	ScopeID      string   `json:"scope_id"`
	Name         string   `json:"name"`
	BaseCurrency string   `json:"base_currency"`
	MonthlyLimit *float64 `json:"monthly_limit"`
	YearlyLimit  *float64 `json:"yearly_limit"`
	WarningPct   int      `json:"warning_pct"`
	Enabled      bool     `json:"enabled"`
	Note         string   `json:"note"`
}

type PatchBudgetInput struct {
	BudgetID     string
	ScopeType    OptionalString
	ScopeID      OptionalString
	Name         OptionalString
	BaseCurrency OptionalString
	MonthlyLimit OptionalNullableFloat
	YearlyLimit  OptionalNullableFloat
	WarningPct   OptionalInt
	Enabled      OptionalBool
	Note         OptionalString
}

type OptionalString struct {
	Set   bool
	Value string
}

type OptionalNullableFloat struct {
	Set   bool
	Value *float64
}

type OptionalInt struct {
	Set   bool
	Value int
}

type OptionalBool struct {
	Set   bool
	Value bool
}

type ExchangeRateRecord struct {
	RateID        string             `json:"rate_id"`
	Provider      string             `json:"provider"`
	BaseCurrency  string             `json:"base_currency"`
	QuoteCurrency string             `json:"quote_currency"`
	Rate          float64            `json:"rate"`
	RateDate      subscriptions.Date `json:"rate_date"`
	FetchedAt     time.Time          `json:"fetched_at"`
	ErrorSummary  string             `json:"error_summary"`
	CreatedAt     time.Time          `json:"created_at"`
	UpdatedAt     time.Time          `json:"updated_at"`
}

type ExchangeRatePair struct {
	Provider      string
	BaseCurrency  string
	QuoteCurrency string
	RateStatus    ExchangeRateStatus
	LatestRate    *ExchangeRateRecord
}

type ExchangeRatePairStatus struct {
	Provider      string                    `json:"provider"`
	BaseCurrency  string                    `json:"base_currency"`
	QuoteCurrency string                    `json:"quote_currency"`
	RateStatus    ExchangeRateStatus        `json:"rate_status"`
	RefreshStatus ExchangeRateRefreshStatus `json:"refresh_status"`
	LastAttemptAt *time.Time                `json:"last_attempt_at,omitempty"`
	NextRetryAt   *time.Time                `json:"next_retry_at,omitempty"`
	AttemptCount  int                       `json:"attempt_count"`
	ErrorSummary  string                    `json:"error_summary,omitempty"`
}

type ExchangeRateUpsert struct {
	Provider      string
	BaseCurrency  string
	QuoteCurrency string
	Rate          float64
	RateDate      subscriptions.Date
	FetchedAt     time.Time
	ErrorSummary  string
}

// MonthEndExchangeRateRequest 是需要回补月末汇率的币对月份：该月有计入成本趋势的外币订阅，
// 但当月末之前没有取得过实时汇率，也还没有回补过该月月末汇率。
type MonthEndExchangeRateRequest struct {
	QuoteCurrency string
	MonthEnd      subscriptions.Date
}

// MonthEndExchangeRateUpsert 写入按日期回补的月末汇率。它只供成本趋势使用，
// 不参与“最新汇率”或“某时刻已知汇率”的选择。
type MonthEndExchangeRateUpsert struct {
	Provider      string
	BaseCurrency  string
	QuoteCurrency string
	MonthEnd      subscriptions.Date
	Rate          float64
	RateDate      subscriptions.Date
	FetchedAt     time.Time
}

type FetchedExchangeRate struct {
	Rate     float64
	RateDate subscriptions.Date
}

type ExchangeRateProvider interface {
	FetchRate(context.Context, string, string) (FetchedExchangeRate, error)
}

// HistoricalExchangeRateProvider 按日期取汇率（返回不晚于该日期的最近一个交易日汇率）。
// 只有 Frankfurter 实现；Fixer 的历史端点受套餐限制，不回补。
type HistoricalExchangeRateProvider interface {
	FetchRateOn(context.Context, string, string, subscriptions.Date) (FetchedExchangeRate, error)
}

type ReminderCandidate struct {
	SubscriptionID   string
	VPSID            string
	VPSDisplayName   string
	DisplayName      string
	ProviderName     string
	RenewAt          subscriptions.Date
	OffsetDays       int
	Kind             ReminderKind
	BaseCurrency     string
	MonthlyPriceBase *float64
	RenewalDecision  string
	LifecycleStatus  string
}

type ReminderDeliveryInput struct {
	SubscriptionID string
	VPSID          string
	RenewAt        subscriptions.Date
	OffsetDays     int
	Kind           ReminderKind
}

const ReminderPendingSummary = "[reminder pending]"
const ReminderAmbiguousSummary = "[reminder outcome unknown]"
const ReminderChannelUnknownSummary = "[channel outcome unknown]"

type ReminderDeliveryUpdate struct {
	Status     string
	Summary    string
	SentAt     *time.Time
	Deliveries []incidents.NotificationDelivery
}

func NormalizeCreateBudgetInput(input CreateBudgetInput) CreateBudgetInput {
	input.ScopeType = strings.ToLower(strings.TrimSpace(input.ScopeType))
	input.ScopeID = strings.TrimSpace(input.ScopeID)
	input.Name = strings.TrimSpace(input.Name)
	input.BaseCurrency = strings.ToUpper(strings.TrimSpace(input.BaseCurrency))
	if input.BaseCurrency == "" {
		input.BaseCurrency = "CNY"
	}
	if input.WarningPct == 0 {
		input.WarningPct = 80
	}
	input.Note = strings.TrimSpace(input.Note)
	return input
}

func ValidateCreateBudgetInput(input CreateBudgetInput) error {
	if !IsValidBudgetScopeType(input.ScopeType) {
		return fmt.Errorf("%w: invalid budget scope_type", ErrInvalidInput)
	}
	if BudgetScopeType(input.ScopeType) != BudgetScopeGlobal && strings.TrimSpace(input.ScopeID) == "" {
		return fmt.Errorf("%w: budget scope_id is required", ErrInvalidInput)
	}
	if input.Name == "" {
		return fmt.Errorf("%w: budget name is required", ErrInvalidInput)
	}
	if !isCurrencyCode(input.BaseCurrency) {
		return fmt.Errorf("%w: budget base_currency must be a 3-letter uppercase code", ErrInvalidInput)
	}
	if input.MonthlyLimit == nil && input.YearlyLimit == nil {
		return fmt.Errorf("%w: budget requires monthly_limit or yearly_limit", ErrInvalidInput)
	}
	if input.MonthlyLimit != nil && !isValidMoney(*input.MonthlyLimit) {
		return fmt.Errorf("%w: monthly_limit must be non-negative money", ErrInvalidInput)
	}
	if input.YearlyLimit != nil && !isValidMoney(*input.YearlyLimit) {
		return fmt.Errorf("%w: yearly_limit must be non-negative money", ErrInvalidInput)
	}
	if input.WarningPct < 1 || input.WarningPct > 100 {
		return fmt.Errorf("%w: warning_pct must be between 1 and 100", ErrInvalidInput)
	}
	return nil
}

func NormalizePatchBudgetInput(input PatchBudgetInput) PatchBudgetInput {
	input.BudgetID = strings.TrimSpace(input.BudgetID)
	input.ScopeType = normalizeOptionalString(input.ScopeType)
	input.ScopeType.Value = strings.ToLower(input.ScopeType.Value)
	input.ScopeID = normalizeOptionalString(input.ScopeID)
	input.Name = normalizeOptionalString(input.Name)
	input.BaseCurrency = normalizeOptionalString(input.BaseCurrency)
	input.BaseCurrency.Value = strings.ToUpper(input.BaseCurrency.Value)
	input.Note = normalizeOptionalString(input.Note)
	return input
}

func ValidatePatchBudgetInput(input PatchBudgetInput) error {
	if input.BudgetID == "" {
		return fmt.Errorf("%w: budget_id is required", ErrInvalidInput)
	}
	if input.ScopeType.Set && !IsValidBudgetScopeType(input.ScopeType.Value) {
		return fmt.Errorf("%w: invalid budget scope_type", ErrInvalidInput)
	}
	if input.ScopeType.Set && BudgetScopeType(input.ScopeType.Value) != BudgetScopeGlobal && input.ScopeID.Set && input.ScopeID.Value == "" {
		return fmt.Errorf("%w: budget scope_id is required", ErrInvalidInput)
	}
	if input.Name.Set && input.Name.Value == "" {
		return fmt.Errorf("%w: budget name is required", ErrInvalidInput)
	}
	if input.BaseCurrency.Set && !isCurrencyCode(input.BaseCurrency.Value) {
		return fmt.Errorf("%w: budget base_currency must be a 3-letter uppercase code", ErrInvalidInput)
	}
	if input.MonthlyLimit.Set && input.MonthlyLimit.Value != nil && !isValidMoney(*input.MonthlyLimit.Value) {
		return fmt.Errorf("%w: monthly_limit must be non-negative money", ErrInvalidInput)
	}
	if input.YearlyLimit.Set && input.YearlyLimit.Value != nil && !isValidMoney(*input.YearlyLimit.Value) {
		return fmt.Errorf("%w: yearly_limit must be non-negative money", ErrInvalidInput)
	}
	if input.WarningPct.Set && (input.WarningPct.Value < 1 || input.WarningPct.Value > 100) {
		return fmt.Errorf("%w: warning_pct must be between 1 and 100", ErrInvalidInput)
	}
	return nil
}

func NormalizeUpsertMonthlyBudgetInput(input UpsertMonthlyBudgetInput) UpsertMonthlyBudgetInput {
	input.BaseCurrency = strings.ToUpper(strings.TrimSpace(input.BaseCurrency))
	if input.BaseCurrency == "" {
		input.BaseCurrency = "CNY"
	}
	if input.WarningPct == 0 {
		input.WarningPct = 80
	}
	input.Note = strings.TrimSpace(input.Note)
	return input
}

func ValidateUpsertMonthlyBudgetInput(input UpsertMonthlyBudgetInput) error {
	if input.BudgetMonth.Time.IsZero() {
		return fmt.Errorf("%w: budget_month is required", ErrInvalidInput)
	}
	month := input.BudgetMonth.Time.UTC()
	if month.Day() != 1 {
		return fmt.Errorf("%w: budget_month must be the first day of a month", ErrInvalidInput)
	}
	if !isCurrencyCode(input.BaseCurrency) {
		return fmt.Errorf("%w: budget base_currency must be a 3-letter uppercase code", ErrInvalidInput)
	}
	if !isValidMoney(input.MonthlyLimit) {
		return fmt.Errorf("%w: monthly_limit must be non-negative money", ErrInvalidInput)
	}
	if input.WarningPct < 1 || input.WarningPct > 100 {
		return fmt.Errorf("%w: warning_pct must be between 1 and 100", ErrInvalidInput)
	}
	return nil
}

func NormalizeBulkUpsertMonthlyBudgetInput(input BulkUpsertMonthlyBudgetInput) BulkUpsertMonthlyBudgetInput {
	input.Scope = MonthlyBudgetBulkScope(strings.ToLower(strings.TrimSpace(string(input.Scope))))
	input.BaseCurrency = strings.ToUpper(strings.TrimSpace(input.BaseCurrency))
	if input.BaseCurrency == "" {
		input.BaseCurrency = "CNY"
	}
	if input.WarningPct == 0 {
		input.WarningPct = 80
	}
	input.Note = strings.TrimSpace(input.Note)
	return input
}

func ValidateBulkUpsertMonthlyBudgetInput(input BulkUpsertMonthlyBudgetInput) error {
	switch input.Scope {
	case MonthlyBudgetBulkScopeAllHistory, MonthlyBudgetBulkScopeRecentYear, MonthlyBudgetBulkScopeCurrentYear:
	default:
		return fmt.Errorf("%w: invalid monthly budget bulk scope", ErrInvalidInput)
	}
	if !isCurrencyCode(input.BaseCurrency) {
		return fmt.Errorf("%w: budget base_currency must be a 3-letter uppercase code", ErrInvalidInput)
	}
	if !isValidMoney(input.MonthlyLimit) {
		return fmt.Errorf("%w: monthly_limit must be non-negative money", ErrInvalidInput)
	}
	if input.WarningPct < 1 || input.WarningPct > 100 {
		return fmt.Errorf("%w: warning_pct must be between 1 and 100", ErrInvalidInput)
	}
	return nil
}

func NormalizeBudgetListFilters(filters BudgetListFilters) BudgetListFilters {
	filters.ScopeType = strings.ToLower(strings.TrimSpace(filters.ScopeType))
	filters.ScopeID = strings.TrimSpace(filters.ScopeID)
	return filters
}

func ValidateBudgetListFilters(filters BudgetListFilters) error {
	if filters.ScopeType != "" && !IsValidBudgetScopeType(filters.ScopeType) {
		return fmt.Errorf("%w: invalid budget scope_type", ErrInvalidInput)
	}
	return nil
}

func (input PatchBudgetInput) HasChanges() bool {
	return input.ScopeType.Set ||
		input.ScopeID.Set ||
		input.Name.Set ||
		input.BaseCurrency.Set ||
		input.MonthlyLimit.Set ||
		input.YearlyLimit.Set ||
		input.WarningPct.Set ||
		input.Enabled.Set ||
		input.Note.Set
}

func PatchString(value string) OptionalString {
	return OptionalString{Set: true, Value: value}
}

func PatchNullableFloat(value *float64) OptionalNullableFloat {
	if value == nil {
		return OptionalNullableFloat{Set: true}
	}
	cloned := *value
	return OptionalNullableFloat{Set: true, Value: &cloned}
}

func PatchInt(value int) OptionalInt {
	return OptionalInt{Set: true, Value: value}
}

func PatchBool(value bool) OptionalBool {
	return OptionalBool{Set: true, Value: value}
}

func IsValidBudgetScopeType(value string) bool {
	switch BudgetScopeType(strings.ToLower(strings.TrimSpace(value))) {
	case BudgetScopeGlobal, BudgetScopeProvider, BudgetScopeLabel, BudgetScopeCategory, BudgetScopeVPS:
		return true
	default:
		return false
	}
}

func EvaluateBudgetStatus(enabled bool, currentMonthly float64, monthlyLimit, yearlyLimit *float64, warningPct int) BudgetStatus {
	if !enabled {
		return BudgetStatusDisabled
	}
	limit := 0.0
	if monthlyLimit != nil {
		limit = *monthlyLimit
	} else if yearlyLimit != nil {
		limit = *yearlyLimit / 12
	}
	if limit <= 0 {
		return BudgetStatusUnknown
	}
	if currentMonthly >= limit {
		return BudgetStatusOver
	}
	warningRatio := float64(warningPct) / 100
	if warningRatio <= 0 {
		warningRatio = 0.8
	}
	if currentMonthly >= limit*warningRatio {
		return BudgetStatusWarning
	}
	return BudgetStatusOK
}

func SortBreakdowns(items []BreakdownItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].MonthlyCost == items[j].MonthlyCost {
			return items[i].Label < items[j].Label
		}
		return items[i].MonthlyCost > items[j].MonthlyCost
	})
}

func normalizeOptionalString(value OptionalString) OptionalString {
	if value.Set {
		value.Value = strings.TrimSpace(value.Value)
	}
	return value
}

func isCurrencyCode(value string) bool {
	if len(value) != 3 {
		return false
	}
	for _, ch := range value {
		if ch < 'A' || ch > 'Z' {
			return false
		}
	}
	return true
}

func isValidMoney(value float64) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return false
	}
	scaled := value * 100
	return math.Abs(scaled-math.Round(scaled)) <= 0.000001
}
