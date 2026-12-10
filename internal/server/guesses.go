package server

// A limit on wrong passwords, so nobody can try password after password:
// the web UI's, and Jellyfin's through the Seerr API. Each address may get
// a password wrong a number of times in a row, then only now and then. Only
// wrong ones count; browsers send the web UI's password with every request.

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

const (
	// How many wrong passwords an address may send in a row, and how often
	// it may try after that. Lenient, so a typo or two never gets in the
	// way, but too slow to guess a password with.
	guessBurst = 10
	guessEvery = 5 * time.Second
	// How many addresses are remembered at most; those that have not got a
	// password wrong for a while are forgotten long before.
	guessClients = 10000
)

// guessLimiter keeps a bucket of tries per address. The zero value is ready
// to use.
type guessLimiter struct {
	mu      sync.Mutex
	clients map[string]*guessBucket
	swept   time.Time
	// The clock; tests set it.
	now func() time.Time
}

type guessBucket struct {
	tries float64 // left, of guessBurst
	at    time.Time
}

// fill adds the tries won back since the bucket was last counted.
func (b *guessBucket) fill(now time.Time) {
	b.tries = min(guessBurst, b.tries+float64(now.Sub(b.at))/float64(guessEvery))
	b.at = now
}

// try takes one of the address's tries, to check a password with. Without
// one left it takes nothing, and says how long until the next. A try is
// taken before the password is checked, so that guesses sent all at once
// count as well.
func (g *guessLimiter) try(r *http.Request) (ok bool, wait time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock()
	key := guessKey(r)
	b := g.clients[key]
	if b == nil {
		g.sweep(now)
		b = &guessBucket{tries: guessBurst, at: now}
		g.clients[key] = b
	}
	b.fill(now)
	if b.tries < 1 {
		return false, time.Duration((1 - b.tries) * float64(guessEvery))
	}
	b.tries--
	return true, 0
}

// refund gives back the try taken for a password that was right.
func (g *guessLimiter) refund(r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := guessKey(r)
	if b := g.clients[key]; b != nil {
		b.fill(g.clock())
		b.tries = min(guessBurst, b.tries+1)
		// One that is full again is as one never seen.
		if b.tries == guessBurst {
			delete(g.clients, key)
		}
	}
}

// sweep forgets the addresses whose tries are all back, once a minute, and
// makes room for one more.
func (g *guessLimiter) sweep(now time.Time) {
	if g.clients == nil {
		g.clients = map[string]*guessBucket{}
	}
	if now.Sub(g.swept) >= time.Minute {
		g.swept = now
		for key, b := range g.clients {
			if b.fill(now); b.tries == guessBurst {
				delete(g.clients, key)
			}
		}
	}
	// Still full, as when many addresses guess at once: forget any one.
	// Which hardly matters, since whoever has that many addresses gets as
	// many tries anyway.
	for key := range g.clients {
		if len(g.clients) < guessClients {
			break
		}
		delete(g.clients, key)
	}
}

func (g *guessLimiter) clock() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// guessKey is the address a request came from. Not X-Forwarded-For, which
// anyone can send; behind a reverse proxy, everyone shares the proxy's. An
// IPv6 address counts as its /64, which one home or server usually has
// whole.
func guessKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

// retryAfter is a wait as a Retry-After header gives it, in whole seconds.
func retryAfter(wait time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(wait.Seconds()))))
}

func tooManyGuesses(wait time.Duration) string {
	return fmt.Sprintf("Too many wrong passwords from your address; try again in %s seconds.", retryAfter(wait))
}
