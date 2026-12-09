package gitgate

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/networkteam/slogutils"

	"github.com/networkteam/sdd/internal/model"
)

const (
	defaultSlotWait = 30 * time.Second
	slotRetryDelay  = 20 * time.Millisecond
	jitterSpread    = 0.1
	retryMinShare   = 0.1
	retryMaxShare   = 0.5
)

type Gate struct {
	stateDir string
	store    ledgerStore
	limits   LimitsFunc
	clones   ClonesFunc
	now      func() time.Time
	rand     func() float64
	slotWait time.Duration
}

type Options struct {
	// StateDir holds remotes.json, its lock, the git-slots and traces
	// directories.
	StateDir string
	Limits   LimitsFunc
	// Clones lists the sdd-owned clones; nil means none.
	Clones ClonesFunc
	// Now defaults to time.Now.
	Now func() time.Time
	// Rand returns a uniform value in [0, 1); defaults to math/rand/v2.
	Rand func() float64
	// SlotWait is how long Run waits for a concurrency slot; 0 means 30s.
	SlotWait time.Duration
}

func New(opts Options) *Gate {
	gate := &Gate{
		stateDir: opts.StateDir,
		store:    ledgerStore{dir: opts.StateDir},
		limits:   opts.Limits,
		clones:   opts.Clones,
		now:      opts.Now,
		rand:     opts.Rand,
		slotWait: opts.SlotWait,
	}
	if gate.now == nil {
		gate.now = time.Now
	}
	if gate.rand == nil {
		gate.rand = rand.Float64
	}
	if gate.slotWait <= 0 {
		gate.slotWait = defaultSlotWait
	}
	return gate
}

type verdict struct {
	due       bool
	viaRetry  bool
	viaCredit bool
	reason    Reason
	next      time.Time
	failedAt  time.Time
	buckets   []string
}

// payment is what may run an operation inside its cooldown: a credit, past a
// success's cooldown, and for a sync the user commands also past a failure's
// back-off.
type payment struct {
	credit      bool
	pastFailure bool
}

type reservation struct {
	minute   int64
	buckets  []string
	viaRetry bool
}

// Due reports whether kind is due for target now, and when it next is. It
// does not look at concurrency slots.
func (g *Gate) Due(target Target, kind Kind) (due bool, next time.Time, err error) {
	now := g.now()
	if target.Protocol == Local {
		return true, now, nil
	}
	limits, err := g.limitsFor(target)
	if err != nil {
		return false, time.Time{}, err
	}
	v, err := g.check(context.Background(), target, kind, limits, now, payment{})
	if err != nil {
		return false, time.Time{}, err
	}
	return v.due, v.next, nil
}

// Run runs op when the gate admits it, else returns *DeferredError without
// running op. While op runs, ctx carries the admission Env reads. A nested Run
// for the same target on an admitted ctx runs op directly: a push's fetch and
// merge belong to the push. op's error is returned as is, joined with any
// failure to record the outcome.
func (g *Gate) Run(ctx context.Context, target Target, kind Kind, op func(ctx context.Context) error) error {
	if target.Protocol == Local {
		return op(withAdmission(ctx, &admission{target: target}))
	}
	current, admitted := admissionFrom(ctx)
	if admitted && current.target == target {
		return op(ctx)
	}
	limits, err := g.limitsFor(target)
	if err != nil {
		return err
	}

	// Checked before waiting for a slot, so an operation in cooldown is not
	// held up to SlotWait only to be refused.
	pay := paymentFor(ctx, kind)
	precheck, err := g.check(ctx, target, kind, limits, g.now(), pay)
	if err != nil {
		return err
	}
	if !precheck.due {
		return g.deferred(target, kind, precheck)
	}

	release, err := g.acquireSlot(ctx, target, kind, limits)
	if err != nil {
		return err
	}
	defer release()

	traceFile, err := g.newTraceFile()
	if err != nil {
		return err
	}
	res, v, err := g.admit(ctx, target, kind, limits, pay)
	if err != nil || !v.due {
		removeErr := os.Remove(traceFile)
		if err != nil {
			return errors.Join(err, removeErr)
		}
		return errors.Join(g.deferred(target, kind, v), removeErr)
	}
	if v.viaCredit {
		slogutils.FromContext(ctx).Debug("git gate: a credit paid for an operation inside its cooldown", "repo", target.Repo, "kind", kind)
	}

	opErr := op(withAdmission(ctx, &admission{target: target, traceFile: traceFile}))

	counts, traceErr := readTrace(traceFile)
	removeErr := os.Remove(traceFile)
	if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		traceErr = errors.Join(traceErr, fmt.Errorf("removing git trace: %w", removeErr))
	}
	recordErr := g.record(context.WithoutCancel(ctx), target, kind, limits, res, counts, traceErr == nil, opErr)
	if traceErr == nil && recordErr == nil {
		return opErr
	}
	return errors.Join(opErr, traceErr, recordErr)
}

// Concurrency is how many operations may run against target's host at once,
// at least one.
func (g *Gate) Concurrency(target Target) (int, error) {
	limits, err := g.limitsFor(target)
	if err != nil {
		return 0, err
	}
	return max(limits.Concurrency, 1), nil
}

// LastAttempt is when the gate last admitted a fetch or push of target; zero
// when it never did.
func (g *Gate) LastAttempt(ctx context.Context, target Target) (time.Time, error) {
	unlock, err := g.store.lock(ctx, true)
	if err != nil {
		return time.Time{}, err
	}
	defer unlock()
	l, err := g.store.read()
	if err != nil {
		return time.Time{}, err
	}
	repo := l.Repos[target.Repo]
	if repo == nil {
		return time.Time{}, nil
	}
	var last time.Time
	for _, record := range []*kindRecord{repo.Fetch, repo.Push} {
		if record != nil && record.LastAttempt.After(last) {
			last = record.LastAttempt
		}
	}
	return last, nil
}

// read reads the ledger with the clones present now; the caller holds the
// lock.
func (g *Gate) read(ctx context.Context) (*ledger, error) {
	l, err := g.store.read()
	if err != nil {
		return nil, err
	}
	if g.clones == nil {
		return l, nil
	}
	clones, err := g.clones(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the sdd-owned clones: %w", err)
	}
	seen := map[string]bool{}
	for _, clone := range clones {
		if !seen[clone.Repo] {
			seen[clone.Repo] = true
			l.clones = append(l.clones, clone)
		}
	}
	return l, nil
}

func (g *Gate) limitsFor(target Target) (Limits, error) {
	if g.limits == nil {
		return Limits{}, errors.New("git gate has no limits")
	}
	return g.limits(target.Host), nil
}

func (g *Gate) deferred(target Target, kind Kind, v verdict) error {
	return &DeferredError{Target: target, Kind: kind, Reason: v.reason, Next: v.next, FailedAt: v.failedAt}
}

func (g *Gate) check(ctx context.Context, target Target, kind Kind, limits Limits, now time.Time, pay payment) (verdict, error) {
	unlock, err := g.store.lock(ctx, true)
	if err != nil {
		return verdict{}, err
	}
	defer unlock()
	l, err := g.read(ctx)
	if err != nil {
		return verdict{}, err
	}
	return evaluate(l, target, kind, limits, now, pay), nil
}

func (g *Gate) admit(ctx context.Context, target Target, kind Kind, limits Limits, pay payment) (reservation, verdict, error) {
	unlock, err := g.store.lock(ctx, false)
	if err != nil {
		return reservation{}, verdict{}, err
	}
	defer unlock()
	l, err := g.read(ctx)
	if err != nil {
		return reservation{}, verdict{}, err
	}
	now := g.now()
	v := evaluate(l, target, kind, limits, now, pay)
	if !v.due {
		return reservation{}, v, nil
	}

	res := reservation{minute: unixMinute(now), buckets: v.buckets, viaRetry: v.viaRetry}
	for _, key := range res.buckets {
		l.Buckets.add(key, res.minute, 1)
		if v.viaCredit {
			l.Spent.add(key, res.minute, 1)
		}
	}
	repo := l.repo(target)
	repo.Protocol = target.Protocol
	record := repo.kind(kind)
	record.LastAttempt = now.UTC()
	record.RetryAt = time.Time{}
	// Holds off other processes while op runs; record replaces it.
	if !res.viaRetry {
		setNext(record, kind, now.Add(l.cooldown(repo, target, kind, limits)))
	}
	err = g.store.write(l, now)
	if err != nil {
		return reservation{}, verdict{}, err
	}
	return res, v, nil
}

// evaluate decides whether kind is due for target at now. With pay.credit, a
// credit in each of target's buckets pays past a cooldown a success started,
// and with pay.pastFailure also past the back-off of a failure the host did
// not rate-limit; never past the floor.
func evaluate(l *ledger, target Target, kind Kind, limits Limits, now time.Time, pay payment) verdict {
	l.accrue(target.Host, limits, now)
	repo := l.Repos[target.Repo]
	if repo == nil {
		repo = &repoRecord{}
	}
	v := verdict{due: true, next: now}

	var record *kindRecord
	if kind == Push {
		record = repo.Push
	} else {
		record = repo.Fetch
	}
	if record != nil && (kind != Clone || record.CloneFailed) && now.Before(record.Next) {
		failed := record.Outcome != "" && record.Outcome != outcomeOK
		held := verdict{reason: ReasonCooldown, next: record.Next}
		if failed {
			held = verdict{reason: ReasonFailed, next: record.Next, failedAt: record.FailedAt}
		}
		floor := record.LastAttempt.Add(creditFloor(kind))
		pastFailure := pay.credit && pay.pastFailure && failed && record.Outcome != outcomeRateLimited
		switch {
		case pastFailure && now.Before(floor):
			held.next = floor
			return held
		case pastFailure && l.hasCredit(repo, target, limits, now):
			v.viaCredit = true
		case !record.RetryAt.IsZero() && !now.Before(record.RetryAt):
			v.viaRetry = true
		case !record.RetryAt.IsZero():
			return verdict{reason: ReasonRetryWait, next: record.RetryAt, failedAt: record.FailedAt}
		case !pay.credit || record.Outcome != outcomeOK || !l.hasCredit(repo, target, limits, now):
			return held
		case now.Before(floor):
			return verdict{reason: ReasonCooldown, next: floor}
		default:
			v.viaCredit = true
		}
	}

	// Automatic fetches leave the rest of each hourly limit to pushes and
	// commanded syncs.
	reserve := kind == Push || pay.credit
	for _, b := range bucketsFor(repo, target, limits) {
		limit := b.limit
		if !reserve {
			limit = model.GitFetchShare(b.limit)
		}
		reason := ReasonHourly
		count, free := l.Buckets.used(b.key, now, limit)
		if count < limit {
			if b.perMinute <= 0 || l.Buckets.minute(b.key, now) < b.perMinute {
				continue
			}
			reason, free = ReasonMinute, time.Unix((unixMinute(now)+1)*60, 0).UTC()
		}
		if v.due || free.After(v.next) {
			v = verdict{reason: reason, next: free}
		}
	}
	if !v.due {
		return v
	}
	for _, b := range bucketsFor(repo, target, limits) {
		v.buckets = append(v.buckets, b.key)
	}
	return v
}

type bucketLimit struct {
	key       string
	limit     int
	perMinute int
}

func bucketsFor(repo *repoRecord, target Target, limits Limits) []bucketLimit {
	if target.Protocol == SSH {
		return []bucketLimit{{bucketKey(target.Host, bucketSSH), limits.SSHPerHour, limits.SSHPerMinute}}
	}
	authenticated, known := repo.authenticated(HTTPS)
	authed := bucketLimit{bucketKey(target.Host, bucketHTTPS), limits.HTTPSPerHour, limits.HTTPSPerMinute}
	anonymous := bucketLimit{bucketKey(target.Host, bucketHTTPSAnon), limits.HTTPSUnauthenticatedPerHour, limits.HTTPSUnauthenticatedPerMinute}
	switch {
	case known && authenticated:
		return []bucketLimit{authed}
	case known:
		return []bucketLimit{anonymous}
	default:
		return []bucketLimit{authed, anonymous}
	}
}

func (g *Gate) record(ctx context.Context, target Target, kind Kind, limits Limits, res reservation, counts traceCounts, traceRead bool, opErr error) error {
	unlock, err := g.store.lock(ctx, false)
	if err != nil {
		return err
	}
	defer unlock()
	l, err := g.read(ctx)
	if err != nil {
		return err
	}
	now := g.now()
	repo := l.repo(target)
	repo.Protocol = target.Protocol
	if traceRead {
		g.countConnections(l, repo, target, res, counts)
	}

	record := repo.kind(kind)
	period := l.cooldown(repo, target, kind, limits)
	result := classify(opErr)
	record.Outcome = result
	record.CloneFailed = kind == Clone && result != outcomeOK
	record.RetryAt = time.Time{}
	if result == outcomeOK {
		record.LastSuccess = now.UTC()
		record.FailedAt = time.Time{}
		record.RetriesUsed = 0
		setNext(record, kind, now.Add(g.jitter(period)))
		return g.store.write(l, now)
	}

	if res.viaRetry {
		record.RetriesUsed++
	} else {
		record.FailedAt = now.UTC()
		record.RetriesUsed = 0
		setNext(record, kind, now.Add(g.jitter(period)))
	}
	if result == outcomeTransport && record.RetriesUsed < limits.Retries {
		window := record.FailedAt.Add(period).Sub(now)
		if window > 0 {
			share := retryMinShare + (retryMaxShare-retryMinShare)*g.rand()
			retryAt := now.Add(time.Duration(float64(window) * share))
			if retryAt.After(record.Next) {
				retryAt = record.Next
			}
			record.RetryAt = retryAt.UTC()
		}
	}
	return g.store.write(l, now)
}

// countConnections replaces the reservation with what the trace saw. A
// credential helper means the server asked for a login after an anonymous
// first request, which counts once against the unauthenticated bucket until
// the repository is known to need a login.
func (g *Gate) countConnections(l *ledger, repo *repoRecord, target Target, res reservation, counts traceCounts) {
	for _, key := range res.buckets {
		l.Buckets.add(key, res.minute, -1)
	}
	if counts.ssh > 0 {
		l.Buckets.add(bucketKey(target.Host, bucketSSH), res.minute, counts.ssh)
	}
	if counts.https == 0 {
		return
	}
	wasAuthenticated, known := repo.authenticated(HTTPS)
	if counts.credentialHelper {
		l.Buckets.add(bucketKey(target.Host, bucketHTTPS), res.minute, counts.https)
		if !known || !wasAuthenticated {
			l.Buckets.add(bucketKey(target.Host, bucketHTTPSAnon), res.minute, 1)
		}
	} else {
		l.Buckets.add(bucketKey(target.Host, bucketHTTPSAnon), res.minute, counts.https)
	}
	if target.Protocol == HTTPS {
		authenticated := counts.credentialHelper
		repo.Authenticated = &authenticated
	}
}

func (g *Gate) jitter(period time.Duration) time.Duration {
	factor := 1 - jitterSpread + 2*jitterSpread*g.rand()
	return time.Duration(float64(period) * factor)
}

// acquireSlot takes one of the host's slot files. flock ties a slot to an open
// file, so the OS frees the slot of a crashed process; a failed TryLock closes
// its file again.
func (g *Gate) acquireSlot(ctx context.Context, target Target, kind Kind, limits Limits) (func(), error) {
	dir := filepath.Join(g.stateDir, "git-slots")
	err := os.MkdirAll(dir, 0o700)
	if err != nil {
		return nil, fmt.Errorf("creating git slot directory: %w", err)
	}
	slots := make([]*flock.Flock, 0, limits.Concurrency)
	for n := range limits.Concurrency {
		slots = append(slots, flock.New(filepath.Join(dir, slotName(target.Host)+"."+strconv.Itoa(n)+".lock")))
	}
	timer := time.NewTimer(g.slotWait)
	defer timer.Stop()
	for {
		for _, slot := range slots {
			taken, err := slot.TryLock()
			if err != nil {
				return nil, fmt.Errorf("taking git slot %s: %w", slot.Path(), err)
			}
			if taken {
				return func() { _ = slot.Unlock() }, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, &DeferredError{Target: target, Kind: kind, Reason: ReasonBusy, Next: g.now()}
		case <-time.After(slotRetryDelay):
		}
	}
}

func slotName(host string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' {
			return r
		}
		return '_'
	}, host)
}

func (g *Gate) newTraceFile() (string, error) {
	dir := filepath.Join(g.stateDir, "traces")
	err := os.MkdirAll(dir, 0o700)
	if err != nil {
		return "", fmt.Errorf("creating git trace directory: %w", err)
	}
	file, err := os.CreateTemp(dir, "*.json")
	if err != nil {
		return "", fmt.Errorf("creating git trace file: %w", err)
	}
	err = file.Close()
	if err != nil {
		return "", fmt.Errorf("creating git trace file: %w", err)
	}
	return file.Name(), nil
}
