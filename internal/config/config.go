// Package config loads and validates the indexer's environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
)

// Config is the full runtime configuration. Secrets are only ever read from the environment.
type Config struct {
	DatabaseURL       string
	Port              int
	RPCURL            string
	NetworkPassphrase string
	CreditPoolID      string
	InputVoucherID    string
	SettlementID      string
	StartLedger       uint32
	PollInterval      time.Duration
	CORSOrigins       []string

	DemoEnabled      bool
	DemoIssuerSecret string
	DemoAdminSecret  string
	TokenAsset       string
}

// ContractIDs returns the three TillCredit contract ids.
func (c Config) ContractIDs() []string {
	return []string{c.CreditPoolID, c.InputVoucherID, c.SettlementID}
}

// Load reads the environment through getenv (os.Getenv in production).
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	req := func(k string) string {
		v := strings.TrimSpace(getenv(k))
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", k))
		}
		return v
	}
	contract := func(k string) string {
		v := req(k)
		if v != "" && !strkey.IsValidContractAddress(v) {
			errs = append(errs, fmt.Errorf("%s is not a contract id", k))
		}
		return v
	}

	c := Config{
		DatabaseURL:       req("DATABASE_URL"),
		RPCURL:            req("RPC_URL"),
		NetworkPassphrase: req("NETWORK_PASSPHRASE"),
		CreditPoolID:      contract("CREDIT_POOL_ID"),
		InputVoucherID:    contract("INPUT_VOUCHER_ID"),
		SettlementID:      contract("HARVEST_SETTLEMENT_ID"),
		Port:              8080,
		PollInterval:      5 * time.Second,
	}

	if v := getenv("PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p <= 0 || p > 65535 {
			errs = append(errs, fmt.Errorf("PORT %q is not a valid port", v))
		}
		c.Port = p
	}
	if v := getenv("START_LEDGER"); v != "" {
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			errs = append(errs, fmt.Errorf("START_LEDGER %q: %w", v, err))
		}
		c.StartLedger = uint32(n)
	}
	if v := getenv("POLL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second {
			errs = append(errs, fmt.Errorf("POLL_INTERVAL %q must be a duration of at least 1s", v))
		}
		c.PollInterval = d
	}
	for _, o := range strings.Split(req("CORS_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			c.CORSOrigins = append(c.CORSOrigins, strings.TrimRight(o, "/"))
		}
	}

	c.DemoEnabled = getenv("DEMO_ENABLED") == "true"
	if c.DemoEnabled {
		if c.NetworkPassphrase == network.PublicNetworkPassphrase {
			errs = append(errs, errors.New("DEMO_ENABLED must not be true on the public network"))
		}
		c.DemoIssuerSecret = req("DEMO_ISSUER_SECRET")
		c.DemoAdminSecret = req("DEMO_ADMIN_SECRET")
		c.TokenAsset = req("TOKEN_ASSET")
		for _, k := range []string{"DEMO_ISSUER_SECRET", "DEMO_ADMIN_SECRET"} {
			if v := getenv(k); v != "" && !strkey.IsValidEd25519SecretSeed(v) {
				errs = append(errs, fmt.Errorf("%s is not a secret seed", k))
			}
		}
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	return c, nil
}

// FromEnv loads configuration from the process environment.
func FromEnv() (Config, error) { return Load(os.Getenv) }
