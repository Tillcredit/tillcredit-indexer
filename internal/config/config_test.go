package config

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/network"
)

func env(over map[string]string) func(string) string {
	base := map[string]string{ //nolint:gosec // public testnet contract IDs, not credentials
		"DATABASE_URL":          "postgres://localhost/tc",
		"RPC_URL":               "https://soroban-testnet.stellar.org",
		"NETWORK_PASSPHRASE":    network.TestNetworkPassphrase,
		"CREDIT_POOL_ID":        "CDVDQHT64F23WSYKJI5S5OAB23OF2N4DPMY4XR6ILZXZDNRLPETGXOLC",
		"INPUT_VOUCHER_ID":      "CBQLEXWSR7TIDWC223266VFYLCJZ5F2CN4DLYGZ6BPZ3N2XTHVZ36SMR",
		"HARVEST_SETTLEMENT_ID": "CB4RRVJM5WMP5C2LYIZYPBDW6HV7UILMU4I2GGWMFBZJ6CJNXN26JTFD",
		"CORS_ORIGINS":          "https://tillcredit.github.io/, http://localhost:3000",
	}
	for k, v := range over {
		base[k] = v
	}
	return func(k string) string { return base[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 8080 || c.PollInterval.Seconds() != 5 {
		t.Fatalf("defaults not applied: %+v", c)
	}
	if len(c.CORSOrigins) != 2 || c.CORSOrigins[0] != "https://tillcredit.github.io" {
		t.Fatalf("cors parsed wrong: %v", c.CORSOrigins)
	}
	if len(c.ContractIDs()) != 3 {
		t.Fatal("want 3 contract ids")
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := Load(env(map[string]string{"DATABASE_URL": "", "CREDIT_POOL_ID": "GABC", "PORT": "x",
		"SNAPSHOT_URL": "http://x", "RECONCILE_INTERVAL": "1s", "DEMO_LIMIT_TOTAL": "0"}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"DATABASE_URL", "CREDIT_POOL_ID", "PORT", "SNAPSHOT_URL", "RECONCILE_INTERVAL", "DEMO_LIMIT_TOTAL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %s: %v", want, err)
		}
	}
}

func TestDemoRefusedOnPublicNetwork(t *testing.T) {
	_, err := Load(env(map[string]string{
		"NETWORK_PASSPHRASE": network.PublicNetworkPassphrase,
		"DEMO_ENABLED":       "true",
		"DEMO_ISSUER_SECRET": "SBX",
		"DEMO_ADMIN_SECRET":  "SBX",
		"TOKEN_ASSET":        "TUSDC:G",
	}))
	if err == nil || !strings.Contains(err.Error(), "public network") {
		t.Fatalf("demo on mainnet must be refused, got %v", err)
	}
}

func TestQuotedValues(t *testing.T) {
	c, err := Load(env(map[string]string{"NETWORK_PASSPHRASE": `"` + network.TestNetworkPassphrase + `"`, "PORT": "'9090'"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.NetworkPassphrase != network.TestNetworkPassphrase || c.Port != 9090 {
		t.Fatalf("quotes kept: %+v", c)
	}
	_, err = Load(env(map[string]string{"NETWORK_PASSPHRASE": `"` + network.PublicNetworkPassphrase + `"`, "DEMO_ENABLED": "true"}))
	if err == nil || !strings.Contains(err.Error(), "public network") {
		t.Fatalf("quotes got the demo past the public network check: %v", err)
	}
}
