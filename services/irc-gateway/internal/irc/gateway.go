package irc

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	mrand "math/rand/v2"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lrstanley/girc"

	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/control"
	"lolo.local/irc-gateway/internal/feedwatch"
	"lolo.local/irc-gateway/internal/state"
	"lolo.local/irc-gateway/internal/trading"
	"lolo.local/irc-gateway/internal/workerclient"
)

type Config struct {
	TradingNetwork                                         string
	CryptoKey                                              string
	StockSplits                                            []trading.Split
	NewsDaily                                              int64
	PublicRequestsDaily                                    int
	FeedInput, FeedOutput                                  int64
	Bouncer                                                *Bouncer
	Address, Nick, User, Pass, OnlyChannel, InitialChannel string
	OwnerAccount                                           string
	PrivateOwnerClaim, GameJobs                            bool
	RegistrationTimeout, PingInterval, PongTimeout         time.Duration
	MentionWait                                            time.Duration
}

func ConfigFromEnv() (Config, error) {
	c := Config{Address: os.Getenv("IRC_TLS_ADDRESS"), Nick: os.Getenv("IRC_NICK"), User: os.Getenv("IRC_SASL_USERNAME"), Pass: os.Getenv("IRC_SASL_PASSWORD"), RegistrationTimeout: 35 * time.Second, PingInterval: 90 * time.Second, PongTimeout: 30 * time.Second, MentionWait: defaultMentionWait}
	c.TradingNetwork = os.Getenv("LOLO_PUBLIC_TRADING_NETWORK")
	if c.TradingNetwork != "" && c.TradingNetwork != "Libera" && c.TradingNetwork != "Rizon" {
		return c, errors.New("invalid public trading network")
	}
	c.CryptoKey = os.Getenv("LIVECOINWATCH_API_KEY")
	splits, splitErr := trading.ParseSplits(os.Getenv("LOLO_STOCK_SPLITS"))
	if splitErr != nil {
		return c, splitErr
	}
	c.StockSplits = splits
	c.NewsDaily = 16000
	c.PublicRequestsDaily = 300
	if raw, ok := os.LookupEnv("LOLO_PUBLIC_REQUESTS_DAILY"); ok {
		n, err := strconv.ParseUint(raw, 10, 31)
		if err != nil {
			return c, errors.New("LOLO_PUBLIC_REQUESTS_DAILY must be a nonnegative request count")
		}
		c.PublicRequestsDaily = int(n)
	}
	c.FeedInput, c.FeedOutput = 20000, 2000
	for key, target := range map[string]*int64{"LOLO_NEWS_EMBED_TOKENS": &c.NewsDaily, "LOLO_FEED_DAILY_INPUT": &c.FeedInput, "LOLO_FEED_DAILY_OUTPUT": &c.FeedOutput} {
		if raw, ok := os.LookupEnv(key); ok {
			n, err := strconv.ParseInt(raw, 10, 32)
			if err != nil || n < 0 {
				return c, fmt.Errorf("%s must be a nonnegative token count", key)
			}
			*target = n
		}
	}
	c.GameJobs = os.Getenv("LOLO_GAME_JOBS") == "1"
	c.OwnerAccount = os.Getenv("IRC_OWNER_ACCOUNT")
	if c.OwnerAccount != "" && (!girc.IsValidNick(c.OwnerAccount) || len(c.OwnerAccount) > 64 || strings.ContainsAny(c.OwnerAccount, "*?")) {
		return c, errors.New("IRC_OWNER_ACCOUNT must be an exact IRC account name")
	}
	var err error
	c.Bouncer, err = bouncerFromEnv()
	if err != nil {
		return c, err
	}
	if c.Bouncer != nil && (c.User != "" || c.Pass != "") {
		return c, errors.New("configure upstream SASL on the bouncer when using IRC_BOUNCER_ADDRESS")
	}
	c.OnlyChannel = os.Getenv("IRC_ONLY_CHANNEL")
	if c.OnlyChannel != "" && !addressing.Channel(c.OnlyChannel) {
		return c, errors.New("IRC_ONLY_CHANNEL must be one IRC channel")
	}
	c.InitialChannel = os.Getenv("IRC_INITIAL_CHANNEL")
	if c.InitialChannel != "" && !addressing.Channel(c.InitialChannel) {
		return c, errors.New("IRC_INITIAL_CHANNEL must be one IRC channel")
	}
	if c.OnlyChannel != "" {
		c.InitialChannel = c.OnlyChannel
	}
	if raw := os.Getenv("IRC_PRIVATE_OWNER_CLAIM"); raw != "" {
		var err error
		c.PrivateOwnerClaim, err = strconv.ParseBool(raw)
		if err != nil || c.PrivateOwnerClaim && c.User == "" && c.Bouncer == nil {
			return c, errors.New("private owner claims require a boolean setting and an authenticated connection")
		}
	}
	if c.Address == "" {
		c.Address = "irc.libera.chat:6697"
	}
	if c.Nick == "" {
		c.Nick = "Lolo"
	}
	host, port, err := net.SplitHostPort(c.Address)
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || host == "" || n < 1 || n > 65535 {
		return c, errors.New("IRC_TLS_ADDRESS must be host:port")
	}
	if !girc.IsValidNick(c.Nick) || len(c.Nick) > 30 || strings.Contains(c.Nick, "?") {
		return c, errors.New("invalid IRC_NICK")
	}
	if (c.User == "") != (c.Pass == "") || strings.ContainsAny(c.User+c.Pass, "\r\n\x00") {
		return c, errors.New("configure both bot SASL credentials or neither")
	}
	return c, nil
}

type Gateway struct {
	tradingURL    atomic.Value
	exchangeOnce  sync.Once
	exchange      *trading.Service
	started       time.Time
	registrations int
	toolRequests  chan lookup
	Config        Config
	DB            *state.Store
	Journal       *state.Journal
	Worker        workerclient.Worker
	Trace         *control.Trace
}

func (g *Gateway) phase(p string) {
	if err := g.DB.Phase(p); err != nil {
		slog.Error("Could not save gateway phase", "error", err)
	}
}
func (g *Gateway) log(conn, level, event, msg string) {
	g.Journal.Emit(state.Event{Connection: conn, Level: level, Component: "gateway", Name: event, Summary: msg})
}
func (g *Gateway) dial(ctx context.Context, id string) (net.Conn, error) {
	started := time.Now()
	host, port, _ := net.SplitHostPort(g.Config.connectAddress())
	g.log(id, "DEBUG", "dns.start", "Resolving IRC server")
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	g.log(id, "DEBUG", "dns.ready", fmt.Sprintf("Resolved %d addresses", len(ips)))
	// Allow the system dialer to race IPv4 and IPv6 addresses (Happy Eyeballs).
	d := net.Dialer{Timeout: 10 * time.Second, Resolver: net.DefaultResolver}
	addr := net.JoinHostPort(host, port)
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	g.log(id, "DEBUG", "tcp.connected", "TCP connected, starting TLS")
	conn := tls.Client(raw, g.Config.clientTLS(host))
	if err = conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	g.Journal.Emit(state.Event{Level: "INFO", Component: "gateway", Connection: id, Name: "tls.ready", Summary: "TLS peer verified", DurationMS: time.Since(started).Milliseconds(), Outcome: "connected"})
	return conn, nil
}

var errAuth = errors.New("bot authentication required or rejected")

func (g *Gateway) Run(ctx context.Context) error {
	marketCtx, stopMarket := context.WithCancel(ctx)
	marketDone := make(chan struct{})
	go func() { defer close(marketDone); g.marketService().Run(marketCtx) }()
	defer func() { stopMarket(); <-marketDone }()
	if pub, ok := g.Worker.(tradingPublisher); g.Config.TradingNetwork != "" && ok {
		work, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); g.runTradingBoard(work, pub) }()
		defer func() { stop(); <-done }()
	}
	if worker, ok := g.Worker.(feedwatch.Worker); ok {
		work, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); g.runFeedWatches(work, worker) }()
		defer func() { stop(); <-done }()
	}
	newsCtx, stopNews := context.WithCancel(ctx)
	newsDone := make(chan struct{})
	go func() { defer close(newsDone); g.newsIndex().Run(newsCtx) }()
	defer func() { stopNews(); <-newsDone }()
	if worker, ok := g.Worker.(gameWorker); g.Config.GameJobs && ok {
		jobContext, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); g.runGameJobs(jobContext, worker) }()
		defer func() { stop(); <-done }()
	}
	if g.Worker != nil {
		return g.runWithTools(ctx)
	}
	return g.run(ctx, g.dial)
}

func (g *Gateway) run(ctx context.Context, dial func(context.Context, string) (net.Conn, error)) error {
	g.started = time.Now()
	g.registrations = 0
	backoff := time.Second
	for ctx.Err() == nil {
		id := rand.Text()[:10]
		g.phase("connecting")
		g.log(id, "INFO", "connection.start", "Connecting to "+g.Config.connectAddress())
		dialCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		conn, err := dial(dialCtx, id)
		cancel()
		started := time.Now()
		if err == nil {
			g.phase("registering")
			err = g.serve(ctx, id, conn)
		}
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errAuth) {
			g.log(id, "ERROR", "auth.refused", "IRC login refused; check the configured credentials")
			return err
		}
		if time.Since(started) > 2*time.Minute {
			backoff = time.Second
		}
		delay := backoff/2 + time.Duration(mrand.Int64N(int64(backoff/2)+1))
		reason := "connection ended"
		if err != nil {
			reason = err.Error()
		}
		g.phase("retrying")
		g.log(id, "WARN", "connection.retry", fmt.Sprintf("%s. Retry in %s", reason, delay.Round(time.Millisecond)))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		backoff = min(backoff*2, time.Minute)
	}
	return nil
}
func (g *Gateway) serve(parent context.Context, id string, conn net.Conn) error {
	ctx, cancel := context.WithCancel(parent)
	w := &wire{aiOut: make(chan aiPacket), aiSent: make(chan string, 1), conn: conn, events: make(chan *girc.Event, 512), outgoing: make(chan string, 256), failed: make(chan error, 1), sent: func(cmd string) {
		g.Journal.Emit(state.Event{Level: "DEBUG", Component: "irc", Name: "wire.send", Connection: id, Direction: "out", Summary: cmd + " sent"})
	}}
	s := newSession(g, w, id)
	var results <-chan completion
	var pulses <-chan time.Time
	if g.Worker != nil {
		s.ai = newAI(ctx)
		results = s.ai.events
		tick := time.NewTicker(80 * time.Millisecond)
		defer tick.Stop()
		pulses = tick.C
	}
	defer func() { cancel(); conn.Close(); w.wg.Wait(); s.closeAI(); s.historyWG.Wait() }()
	w.start(ctx)
	if b := g.Config.Bouncer; b != nil {
		if err := w.write("PASS :" + b.Username + ":" + b.Password); err != nil {
			return err
		}
	}
	for _, line := range []string{"CAP LS 302", "NICK " + s.nick, "USER lolo 0 * :Lolo"} {
		if err := w.write(line); err != nil {
			return err
		}
	}
	timer := time.NewTimer(g.Config.RegistrationTimeout)
	defer timer.Stop()
	ping := time.NewTicker(g.Config.PingInterval)
	defer ping.Stop()
	reminders := time.NewTicker(time.Second)
	defer reminders.Stop()
	var pongTimeout <-chan time.Time
	var waiting string
	var pingSent time.Time
	for {
		select {
		case <-ctx.Done():
			if g.Config.Bouncer == nil {
				_ = w.write("QUIT :Lolo shutting down")
			}
			return nil
		case done := <-s.historyFinished:
			s.finishHistory(done)
		case done := <-s.marketFinished:
			s.finishMarket(done)
		case done := <-s.newsFinished:
			s.finishNews(done)
		case done := <-s.feedFinished:
			s.finishFeed(done)
		case done := <-s.hostFinished:
			s.finishHost(done)
		case req := <-g.toolRequests:
			s.toolLookup(req)
		case e := <-results:
			s.completeAI(e)
		case now := <-pulses:
			s.tickAI(now)
		case now := <-reminders.C:
			s.probeUpstream(now)
			if err := s.deliverTrades(ctx, now); err != nil {
				g.log(id, "ERROR", "trade.delivery", "Could not deliver trade results")
			}
			if err := s.deliverReminder(ctx, now); err != nil {
				g.log(id, "ERROR", "reminder.read", "Could not read pending reminders")
			}
			if err := s.deliverGameNotice(ctx, now); err != nil {
				g.log(id, "ERROR", "game.notice", "Could not read pending game notices")
			}
			if err := s.deliverFeed(ctx); err != nil {
				g.log(id, "ERROR", "feed.delivery", "Could not read pending news alerts")
			}
		case sent := <-w.aiSent:
			if sent == "reminder" {
				s.sendingReminder = 0
			} else if sent == "trade-notice" {
				s.sendingTrade = false
			} else if sent == "game-notice" {
				s.sendingGame = false
			} else {
				s.writtenAI(sent)
			}
		case err := <-w.failed:
			return err
		case <-timer.C:
			if !s.ready {
				return errors.New("IRC registration timed out")
			}
		case <-ping.C:
			if s.ready && waiting == "" {
				waiting = rand.Text()[:12]
				pingSent = time.Now()
				if err := w.write("PING :" + waiting); err != nil {
					return err
				}
				pongTimeout = time.After(g.Config.PongTimeout)
			}
		case <-pongTimeout:
			return errors.New("IRC PONG timed out")
		case <-s.nickRetry:
			s.tryPreferredNick(time.Now())
		case e, ok := <-w.events:
			if !ok {
				return w.readErr
			}
			if e.Command == "PONG" && waiting != "" && e.Last() == waiting {
				s.lastPong = time.Now()
				s.latency = s.lastPong.Sub(pingSent)
				waiting = ""
				pongTimeout = nil
			}
			if err := s.handle(e); err != nil {
				return err
			}
		}
	}
}
