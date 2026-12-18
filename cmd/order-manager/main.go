// Command order-manager runs the user's order manager: dev_sdk's
// ordermanager on a server of theirs that stays on. It holds their exchange
// key, connects to kdraigo (outbound only: it listens on no port), declares
// itself a live session of kind order_manager, builds the tickets of the
// AI's plans on its own account's numbers and limits, and places only what
// the user confirmed. kdraigo never sees the exchange key.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kdraigo/dev_sdk/exchange/live"
	"github.com/kdraigo/dev_sdk/ordermanager"
	"github.com/kdraigo/dev_sdk/orderplan"
	"github.com/kdraigo/dev_sdk/telemetry"
	"github.com/kdraigo/dev_sdk/types"
	"github.com/kdraigo/order_manager/internal/config"
)

// version is set at build time (-ldflags "-X main.version=v0.1.0").
var version = "dev"

func main() {
	path := flag.String("config", "/etc/kdraigo-om/manager.yaml", "the manager's file")
	check := flag.Bool("check", false, "check the files and keys, print what would run, and exit")
	flag.Parse()
	logger := log.New(os.Stderr, "", log.LstdFlags|log.LUTC)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path, *check, logger); err != nil {
		logger.Printf("order-manager: %v", err)
		os.Exit(1)
	}
}

// setup is what the manager runs with, every file read and checked.
type setup struct {
	manager *config.Config
	orders  *ordermanager.Config
	kdraigo config.Key
	keys    ordermanager.Keys
}

func load(path string) (*setup, error) {
	mc, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	probs := mc.Problems()
	if mc.Orders == "" {
		return nil, errors.New(strings.Join(probs, "\n"))
	}
	oc, err := ordermanager.Load(mc.Orders)
	if err != nil {
		return nil, fmt.Errorf("orders file %s: %w", mc.Orders, err)
	}
	probs = append(probs, oc.Problems()...)
	if len(probs) > 0 {
		return nil, errors.New("fix these first:\n  - " + strings.Join(probs, "\n  - "))
	}
	key, err := mc.KdraigoKey()
	if err != nil {
		return nil, err
	}
	keys, err := oc.Keys()
	if err != nil {
		return nil, err
	}
	// The SDK's own gate: real money only with the operator's word in the
	// service's environment, which this program never sets.
	if oc.Mainnet() && os.Getenv("KDRAIGO_LIVE_ARMED") != "1" {
		return nil, errors.New("network is mainnet: set KDRAIGO_LIVE_ARMED=1 in the service's environment to place real orders")
	}
	return &setup{manager: mc, orders: oc, kdraigo: key, keys: keys}, nil
}

func run(ctx context.Context, path string, check bool, logger *log.Logger) error {
	s, err := load(path)
	if err != nil {
		return err
	}
	if check {
		fmt.Print(summary(s))
		fmt.Print(tradFiLine(ctx, s))
		return nil
	}
	dir := s.manager.StateDir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("state_dir: %w", err)
	}

	// One manager per account on this machine: two would place each
	// confirmed order twice (wiki bug #76).
	lock, holder, err := ordermanager.TryLockExecutor(dir, s.kdraigo.KeyID)
	if err != nil {
		return fmt.Errorf("the lock in %s: %w", dir, err)
	}
	if lock == nil {
		return fmt.Errorf("another order manager runs for this account on this machine (process %d, since %s UTC)", holder.PID, holder.Started.UTC().Format(time.DateTime))
	}
	defer lock.Release()

	journal, err := ordermanager.OpenJournal(filepath.Join(dir, "orders-journal.jsonl"))
	if err != nil {
		return fmt.Errorf("the journal: %w", err)
	}
	// The limit entries it follows (Milestone 2a): each rests beside its
	// stop, and the target is placed at the fill, also after a restart.
	plans, err := ordermanager.OpenPlanBook(filepath.Join(dir, "resting-plans.json"))
	if err != nil {
		return fmt.Errorf("the resting plans: %w", err)
	}
	oc, key := s.orders, s.kdraigo
	console, err := ordermanager.OpenConsole(ordermanager.AccountConsoleFile(dir, key.KeyID), func(sessionID string) telemetry.Publisher {
		return telemetry.NewPublisher(sessionID, s.manager.Kdraigo.TelemetryURL, key.KeyID, key.PrivateKey, oc.Venue, "",
			telemetry.WithEnvironment(string(oc.Environment())), telemetry.WithKind(telemetry.KindOrderManager))
	})
	if err != nil {
		return fmt.Errorf("the live-console session: %w", err)
	}
	console.Named(s.manager.Name)

	// Its id on kdraigo's order stream is its live session's: the Chart page
	// finds it by either.
	id := console.SessionID()
	server := ordermanager.HTTPServer{Endpoint: s.manager.Kdraigo.Endpoint, KeyID: key.KeyID, PrivateKey: key.PrivateKey, Kind: ordermanager.KindManager}
	exec := ordermanager.New(oc, server, ordermanager.LiveVenues(oc, s.keys), journal, id, logger.Printf).
		WithConsole(console).
		WithHost("the order manager " + s.manager.Name).
		// It reports its state for the Chart page and takes the user's own
		// orders from it (Slice 2).
		AsManager(s.manager.Name).
		WithPlans(plans).
		// Its state carries its limits, and whether the account may trade
		// TradFi perpetuals, checked every hour (agent feedback F7).
		WithTradFi(ordermanager.LiveTradFi(oc, s.keys))

	logger.Printf("order-manager %s: %q on %s %s, session %s", version, s.manager.Name, oc.Venue, oc.Network, id)
	exec.Run(ctx)
	// The "stopped" report goes in the background: give it a moment.
	if exec.StopReported() {
		time.Sleep(1500 * time.Millisecond)
	}
	logger.Printf("order-manager: stopped")
	return nil
}

// summary is what --check prints: what would run, and the limits it keeps.
func summary(s *setup) string {
	oc, l := s.orders, s.orders.Limits
	var b strings.Builder
	fmt.Fprintf(&b, "order manager %q, version %s\n", s.manager.Name, version)
	fmt.Fprintf(&b, "  kdraigo: %s (telemetry %s), key %s\n", s.manager.Kdraigo.Endpoint, s.manager.Kdraigo.TelemetryURL, s.kdraigo.KeyID)
	fmt.Fprintf(&b, "  exchange: %s %s; state in %s\n", oc.Venue, oc.Network, s.manager.StateDir)
	fmt.Fprintf(&b, "  limits: risk %g USDT a trade", l.RiskPerTrade)
	for m, r := range l.RiskPerMarket {
		fmt.Fprintf(&b, " (%s %g)", m, r)
	}
	fmt.Fprintf(&b, ", positions up to %g USDT, leverage %gx (max %gx), %d open at most, daily loss %g USDT\n",
		l.MaxPositionValue, l.Leverage, l.MaxLeverage, l.MaxOpenPositions, l.MaxDailyLoss)
	if l.MinRewardToRisk > 0 {
		fmt.Fprintf(&b, "  at least %gR a plan\n", l.MinRewardToRisk)
	}
	if l.MaxOrdersPerDay > 0 {
		fmt.Fprintf(&b, "  at most %d new positions a day\n", l.MaxOrdersPerDay)
	}
	if len(l.Markets) > 0 {
		fmt.Fprintf(&b, "  markets: %s\n", strings.Join(l.Markets, ", "))
	}
	if l.MaxLimitGap > 0 {
		fmt.Fprintf(&b, "  limit entries up to %g%% from the price, each resting beside its stop for 24 hours at most; the target is placed at the fill\n", l.MaxLimitGap*100)
		fmt.Fprintf(&b, "  armed entries (arm on a bar's close) wait for their bar %g hours unless the order names a time (%g days at most)\n",
			orderplan.DefaultArmWait.Hours(), orderplan.MaxConditionWait.Hours()/24)
	} else {
		fmt.Fprintf(&b, "  limit entries: off (limits.max_limit_gap is 0)\n")
	}
	fmt.Fprintf(&b, "  a stop with every order you place by hand: %v; place the AI's orders without asking (with the switch on kdraigo.com): %v\n", oc.StopRequired(), oc.AutoAllowed)
	fmt.Fprintf(&b, "  proposals accepted from: %s (hosted is a browser AI: claude.ai, ChatGPT; its orders always wait for your yes)\n", strings.Join(oc.AcceptsFrom(), ", "))
	return b.String()
}

// tradFiAccess is live.TradFiAccess; a test stands in for it.
var tradFiAccess = live.TradFiAccess

// tradFiLine is what --check says of Binance's TradFi perpetuals (gold, oil,
// stocks, ETFs): whether the account signed the agreement they need (wiki bug
// #95). It sends Binance a test order, which is never matched, and changes
// nothing on the account.
func tradFiLine(ctx context.Context, s *setup) string {
	oc := s.orders
	if oc.Venue != "binance_futures" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	const what = "  TradFi perpetuals (gold, oil, stocks, ETFs): "
	sym, err := tradFiAccess(ctx, oc.Environment(), types.Credentials{APIKey: s.keys.APIKey, APISecret: s.keys.APISecret})
	switch {
	case err == nil:
		return what + "open to this account (a test order on " + sym + " passed)\n"
	case errors.Is(err, live.ErrTradFiAgreement):
		return what + "NOT open: " + err.Error() + "\n"
	case errors.Is(err, live.ErrNoTradFi):
		return what + "none listed on " + oc.Network + "\n"
	default:
		return what + "could not be checked (" + err.Error() + ")\n"
	}
}
