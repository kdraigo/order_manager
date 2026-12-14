# order_manager

Your own order manager for [kdraigo](https://kdraigo.com): a small program on a server of yours that holds your exchange key and places the orders you and your AI make on kdraigo. It stays on while your computer is closed.

It is [dev_sdk](https://github.com/kdraigo/dev_sdk)'s `ordermanager` run on its own. The same executor runs inside the local `kdraigo-mcp` while your computer is on.

## What it does

- Connects to kdraigo **outbound only**: it listens on no port.
- Declares itself a live session of kind `order_manager`, with heartbeats, so the Live page and the Chart page see it while it runs.
- When your AI proposes an order from one of your position drawings:
  - your AI is your own `kdraigo-mcp` (Claude Code, Claude Desktop), or, if you allow it, a browser AI: claude.ai or ChatGPT through kdraigo's connector, on a computer or a phone (see "Who may propose");
  - kdraigo reads the drawing and sends the plan here;
  - the manager builds the exact order on **this account's** numbers (price, contract rules, balance, positions) and **your limits in this server's file**;
  - you confirm it on kdraigo.com or in Telegram;
  - the manager checks it again, places it, and reads it back from the exchange.
- Every order is checked against your limits before it is placed:
  - risk per trade, and per market;
  - position value and leverage;
  - open positions;
  - daily loss;
  - orders per day, allowed markets, minimum reward to risk.
- A journal keeps an order from being placed twice, including across a crash. It also records each proposal the manager built and where it came from: it places a confirmed proposal only if it built it.
- **Limit entries on Binance**, which holds no stop or target on an order:
  - the entry rests beside a reduce-only stop for its whole size, so it is protected from the moment it fills, even while the manager is down;
  - the manager places the target when the entry fills, or as soon as it is back if it was down then;
  - if the entry is cancelled unfilled, the manager takes the stop back;
  - an entry that has not filled after 24 hours is cancelled;
  - the entries it follows are kept in `state_dir/resting-plans.json`, so a restart carries on;
  - `limits.max_limit_gap` sets how far from the price a limit may rest (0 turns limit entries off).
- **The positions it opens are followed until they are closed** (Binance):
  - several targets (up to 4), each taking its part of the position, for example half, a quarter, and the rest;
  - optionally, the stop moves to the entry once the first target fills (with the price back near the entry, once there is room again; a stop past it already stays);
  - a target that could not be placed is placed again;
  - once the position is closed, by its stop, its last target or by hand, whatever still rests on the contract is cancelled (Binance does not cancel one exit when the other fills).
- **Conditions**, checked on closed bars read from the exchange (up to 4 an order):
  - cancel a resting limit entry when a bar of a timeframe (5m to 1d) closes above or below a price, or at a chosen time (instead of 24 hours);
  - close the open position at market when a bar closes beyond a price; the exchange's stop and targets stay until then;
  - only bars that closed after the order (or the fill) count; they are part of the order you confirm.
- **Armed entries** (arm on close, from your AI's proposals): a confirmed limit order that waits for a bar's close,
  with nothing on the exchange until then:
  - a short arms on a 5m–1d close below a level, with its limit at or above it (the retest); a long on a close above,
    with its limit at or below it;
  - once the bar closes, the manager checks the order again (your limits, the account, the limit resting rather than
    filling at once) and places the limit with its stop, as any limit entry; a failed check ends it unplaced;
  - it waits 7 days at most, or until a time you set; another order opening on the contract ends it;
  - the size is fixed when you confirm; you can cancel it from the Chart page, or your AI can propose that.
- **Stop rules**: "when X, move the stop to Y", once each (up to 4 an order):
  - X: a target fills (one before the last), the price reaches a level or +kR from the fill, or a bar closes
    above or below a level;
  - Y: the entry, the entry + fees (about 0.1%), a target's price, or a price;
  - for example "after target 1, the stop to the entry; after target 2, to target 1";
  - the stop only ever tightens; a move too near the price, or one the price is back past, waits until there is room;
  - the new stop is placed before the old one is taken back, so the position is never without one.
- **A trailing stop** (one an order): after each closed bar of a timeframe (5m to 1d), the stop moves behind the
  best price since the trail started:
  - by a distance, a percent, or k × ATR (the "chandelier" stop), or under the lowest low of the last N bars (over
    the highest high for a short);
  - from the fill, after a target fills, or once the price reaches a level or +kR;
  - only tighter, by at least 0.05% of the price; a step within `min_stop_gap` of the price is skipped, and the next
    bar computes it again;
  - after the manager was down, the bars it missed are read at once, and the stop lands where it would have been;
  - with stop rules too, whichever is tightest moves the stop, once a round.

## Who may propose

`accept_proposals_from` in `orders.yaml` lists where your AI's proposals may come from:

| Value | Who | |
|---|---|---|
| `local` | your own `kdraigo-mcp` (Claude Code, Claude Desktop) or a script with your kdraigo key | the default |
| `hosted` | a browser AI: claude.ai or ChatGPT through kdraigo's connector, on a computer or a phone | add it to allow it |

- Left out, it is `[local]`. Your own orders from the Chart page are always taken.
- A proposal from an origin not listed is refused before anything is built, with words your AI can repeat.
- The manager checks the origin again before it places, and places only what it built itself.
- A browser AI's order always waits for your Confirm, even with `auto_allowed` on.
- Change it on this server, then restart the manager. kdraigo and the AI cannot change it.

kdraigo never sees the exchange key. kdraigo and the AI cannot change your limits: they live in a file on this server.

## Install

Build it (Go 1.25.9):

```sh
go install github.com/kdraigo/order_manager/cmd/order-manager@latest
sudo install -m 755 ~/go/bin/order-manager /usr/local/bin/order-manager
```

Create its user and folder:

```sh
sudo useradd --system --no-create-home --shell /usr/sbin/nologin kdraigo-om
sudo install -d -m 750 -o root -g kdraigo-om /etc/kdraigo-om
sudo cp deploy/examples/manager.yaml deploy/examples/orders.yaml /etc/kdraigo-om/
```

### The exchange key

Use an exchange **sub-account of its own**, never one a bot trades on.

1. Generate an Ed25519 key **on this server**. The private key never leaves it:

   ```sh
   sudo sh -c 'umask 077 && openssl genpkey -algorithm ed25519 -out /etc/kdraigo-om/exchange-private.pem'
   sudo openssl pkey -in /etc/kdraigo-om/exchange-private.pem -pubout
   ```

2. On the exchange, create an API key from that public key ("self-generated"). Give it:
   - futures trading only;
   - **no withdrawals, no transfers**;
   - an IP whitelist with **this server's address only**.
3. Write `/etc/kdraigo-om/exchange-key.yaml` with `api_key` (the exchange's key id) and `api_secret` (the PEM private key). Set mode 600, owner `kdraigo-om`.

### The kdraigo key

Create an API key on kdraigo.com/account for this manager. Write `/etc/kdraigo-om/kdraigo.key` with `key_id` and `private_key`. Set mode 600, owner `kdraigo-om`.

### Check, then run

```sh
sudo -u kdraigo-om order-manager --config /etc/kdraigo-om/manager.yaml --check
sudo cp deploy/systemd/kdraigo-order-manager.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now kdraigo-order-manager
journalctl -u kdraigo-order-manager -f
```

`--check` reads every file and key, and prints what would run and the limits it keeps.

**Real money:** set `network: mainnet` in `orders.yaml`, and put `KDRAIGO_LIVE_ARMED=1` in `/etc/kdraigo-om/env` (owned by root, mode 600). Without it, a mainnet file is refused at start.

## Stopping it

| What you do | What happens |
|---|---|
| `sudo systemctl stop kdraigo-order-manager` | The orders already on the exchange stay, so open positions keep their stops. |
| Delete the API key on the exchange | Everything stops at once. |
| Leave auto-place off | Nothing new is placed without your yes. |
| Reach `max_daily_loss` | New entries are blocked by themselves. |

## Files

| File | What it is |
|---|---|
| `/etc/kdraigo-om/manager.yaml` | name, state folder, kdraigo endpoint and key |
| `/etc/kdraigo-om/orders.yaml` | venue, network, exchange key file, limits ([example](deploy/examples/orders.yaml)) |
| `/etc/kdraigo-om/env` | `KDRAIGO_LIVE_ARMED=1` for real money |
| `/var/lib/kdraigo-om/` | journal, live-console session, lock |

## License

MIT
