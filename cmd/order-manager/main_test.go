package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kdraigo/dev_sdk/exchange/live"
	"github.com/kdraigo/dev_sdk/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// files writes a working setup: manager.yaml, the orders file, the exchange
// key and the kdraigo key. network is testnet or mainnet.
func files(t *testing.T, network string) string {
	t.Helper()
	dir := t.TempDir()
	_, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	w := func(name, body string, mode os.FileMode) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), mode))
	}
	w("kdraigo.key", "key_id: k-1\nprivate_key: "+hex.EncodeToString(priv)+"\n", 0o600)
	w("exchange-key.yaml", "api_key: a\napi_secret: s\n", 0o600)
	w("orders.yaml", `venue: binance_futures
network: `+network+`
key_file: exchange-key.yaml
limits:
  risk_per_trade: 1
  risk_per_market: {BTCUSDT: 2}
  max_position_value: 70
  leverage: 2
  max_leverage: 3
  max_open_positions: 3
  max_daily_loss: 3
  max_entry_gap: 0.005
  max_limit_gap: 0.02
  min_stop_gap: 0.003
  min_reward_to_risk: 1.5
  max_orders_per_day: 6
tolerance:
  price_drift: 0.003
  risk_slack: 0.15
`, 0o600)
	w("manager.yaml", "name: bots-1\nstate_dir: state\norders: orders.yaml\nkdraigo:\n  key_file: kdraigo.key\n", 0o644)
	return filepath.Join(dir, "manager.yaml")
}

func TestLoad(t *testing.T) {
	s, err := load(files(t, "testnet"))
	require.NoError(t, err)
	assert.Equal(t, "bots-1", s.manager.Name)
	assert.Equal(t, 2.0, s.orders.Limits.Plan().RiskFor("BTCUSDT"))
	assert.Equal(t, 1.0, s.orders.Limits.Plan().RiskFor("BCHUSDT"))
	assert.True(t, s.orders.StopRequired(), "a stop with every manual order unless turned off")

	out := summary(s)
	assert.Contains(t, out, `order manager "bots-1"`)
	assert.Contains(t, out, "binance_futures testnet")
	assert.Contains(t, out, "risk 1 USDT a trade (BTCUSDT 2)")
	assert.Contains(t, out, "at least 1.5R a plan")
	assert.Contains(t, out, "at most 6 new positions a day")
	assert.Contains(t, out, "proposals accepted from: local (", "only your own kdraigo-mcp unless the file adds hosted")
	assert.Contains(t, out, "armed entries (arm on a bar's close) wait for their bar 48 hours unless the order names a time (7 days at most)\n")
}

// Real money needs the operator's word in the environment: the program never
// sets it.
func TestLoadMainnetNeedsArming(t *testing.T) {
	path := files(t, "mainnet")
	t.Setenv("KDRAIGO_LIVE_ARMED", "")
	_, err := load(path)
	assert.ErrorContains(t, err, "KDRAIGO_LIVE_ARMED=1")
	t.Setenv("KDRAIGO_LIVE_ARMED", "1")
	_, err = load(path)
	assert.NoError(t, err)
}

func TestLoadRefuses(t *testing.T) {
	path := files(t, "testnet")
	dir := filepath.Dir(path)
	require.NoError(t, os.Chmod(filepath.Join(dir, "exchange-key.yaml"), 0o644))
	_, err := load(path)
	assert.ErrorContains(t, err, "chmod 600")

	require.NoError(t, os.WriteFile(path, []byte("state_dir: s\norders: orders.yaml\nkdraigo:\n  key_file: kdraigo.key\n"), 0o644))
	_, err = load(path)
	assert.ErrorContains(t, err, "name is not set")
}

// --check says whether the account may trade Binance's TradFi perpetuals
// (wiki bug #95), with the key from the orders file.
func TestTradFiLine(t *testing.T) {
	s, err := load(files(t, "testnet"))
	require.NoError(t, err)
	var answer error
	var got types.Credentials
	var env types.Environment
	defer func(f func(context.Context, types.Environment, types.Credentials) (string, error)) { tradFiAccess = f }(tradFiAccess)
	tradFiAccess = func(_ context.Context, e types.Environment, c types.Credentials) (string, error) {
		env, got = e, c
		return "XAUUSDT", answer
	}
	ctx := context.Background()

	assert.Equal(t, "  TradFi perpetuals (gold, oil, stocks, ETFs): open to this account (a test order on XAUUSDT passed)\n", tradFiLine(ctx, s))
	assert.Equal(t, types.Credentials{APIKey: "a", APISecret: "s"}, got)
	assert.Equal(t, types.EnvTestBinanceFutures, env)

	answer = live.ErrTradFiAgreement
	assert.Contains(t, tradFiLine(ctx, s), "NOT open: this account has not signed Binance's TradFi-Perps agreement")

	answer = live.ErrNoTradFi
	assert.Equal(t, "  TradFi perpetuals (gold, oil, stocks, ETFs): none listed on testnet\n", tradFiLine(ctx, s))

	answer = errors.New("server time: timeout")
	assert.Contains(t, tradFiLine(ctx, s), "could not be checked (server time: timeout)")

	s.orders.Venue = "bybit_futures"
	assert.Empty(t, tradFiLine(ctx, s), "Binance only")
}
