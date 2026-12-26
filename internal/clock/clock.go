// Package clock monitors the synchronization state, the maximum error and the
// TAI offset of the local clock (SPEC §8.3). The values feed the Error
// Estimate of every TWAMP-Test packet (SPEC §8.4), the daemon's status and
// metrics, and the PTPv2 timestamps (SPEC §8.7).
//
// On Linux the state is read with adjtimex(2) once a second: the clock is
// synchronized when the clock state is not TIME_ERROR and STA_UNSYNC is clear,
// and the maximum error is the kernel's maxerror. The TAI offset is the
// kernel's tai, of which 0 means that nobody set it. Each can be overridden
// by configuration because some environments never update the kernel state.
package clock

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// maxErrorLimit is the largest maximum error the kernel reports (NTP_PHASE_LIMIT,
// 16 s): the value of maxerror once no time source has updated the clock for a
// while. Status also reports it when the clock state cannot be read.
//
//declscope:shared // the kernel reader (adjtimex_linux.go) clamps maxerror to it
const maxErrorLimit = 16 * time.Second

// pollInterval is how often the kernel state is read.
const pollInterval = time.Second

// Sync selects how the synchronization state is determined (clock.sync).
type Sync uint8

// The values of Sync, as ParseSync returns them.
const (
	// SyncAuto reads the state from the kernel.
	SyncAuto Sync = iota
	// SyncSynced always reports a synchronized clock.
	SyncSynced
	// SyncUnsynced always reports an unsynchronized clock.
	SyncUnsynced
)

// String returns the configuration name of s.
func (s Sync) String() string {
	switch s {
	case SyncAuto:
		return "auto"
	case SyncSynced:
		return "synced"
	case SyncUnsynced:
		return "unsynced"
	default:
		return fmt.Sprintf("Sync(%d)", uint8(s))
	}
}

// ParseSync parses a clock.sync configuration value.
func ParseSync(s string) (Sync, error) {
	switch s {
	case "auto", "":
		return SyncAuto, nil
	case "synced":
		return SyncSynced, nil
	case "unsynced":
		return SyncUnsynced, nil
	default:
		return 0, fmt.Errorf("clock: unknown sync mode %q (want auto, synced or unsynced)", s)
	}
}

// maxTAIOffset is the largest TAI offset a configuration may state. It is
// 37 s since 2017 and grows by a second with each leap second.
const maxTAIOffset = 100 * time.Second

// TAI is a value of clock.tai_offset. The zero value is auto: the kernel's
// TAI offset.
type TAI struct {
	offset time.Duration
	// set tells an offset, 0 included, from auto.
	set bool
}

// ParseTAI parses a clock.tai_offset configuration value: "auto", or a
// duration of whole seconds from 0s to 100s such as "37s".
func ParseTAI(s string) (TAI, error) {
	if s == "auto" || s == "" {
		return TAI{}, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 || d > maxTAIOffset || d%time.Second != 0 {
		return TAI{}, fmt.Errorf("clock: TAI offset %q is not auto or whole seconds in 0s-%v", s, maxTAIOffset)
	}
	return TAI{offset: d, set: true}, nil
}

// Config overrides what the kernel reports.
type Config struct {
	// Sync overrides the synchronization state unless it is SyncAuto.
	Sync Sync
	// MaxError overrides the maximum error when positive (clock.max_error).
	MaxError time.Duration
	// TAI overrides the TAI offset unless it is the zero value
	// (clock.tai_offset).
	TAI TAI
	// Logger receives a record whenever the synchronization state or the
	// kernel's TAI offset changes. Nil disables logging.
	Logger *slog.Logger
}

// state is one reading of the kernel clock state.
//
//declscope:shared // each platform file fills it in
type state struct {
	synced bool
	maxErr time.Duration
	// tai is TAI − UTC; 0 when the kernel does not know it.
	tai time.Duration
}

// source reads the kernel clock state.
//
//declscope:shared // the hook each platform file implements, and tests replace
type source interface {
	read() (state, error)
}

// Monitor tracks the local clock state. Its methods are safe for concurrent
// use.
type Monitor struct {
	cfg   Config
	src   source
	start sync.Once

	mu    sync.Mutex
	state state
	known bool // at least one poll has completed
	// failing is set while the kernel state cannot be read; poll alone
	// touches it.
	failing bool
}

// NewMonitor returns a Monitor reading the system clock. Until Start is called
// the kernel is not read: Status reports an unsynchronized clock with
// 16 s, subject to cfg.
func NewMonitor(cfg Config) *Monitor {
	return newMonitor(cfg, systemSource())
}

func newMonitor(cfg Config, src source) *Monitor {
	return &Monitor{cfg: cfg, src: src, state: state{maxErr: maxErrorLimit}}
}

// Start reads the clock once, so that Status is current when Start returns,
// and then keeps reading it every second until ctx is done. When cfg
// overrides the state, the maximum error and the TAI offset, nothing is
// read. Calls after the first do nothing.
func (m *Monitor) Start(ctx context.Context) {
	m.start.Do(func() {
		if m.cfg.Sync != SyncAuto && m.cfg.MaxError > 0 && m.cfg.TAI.set {
			return
		}
		m.poll()
		go m.run(ctx)
	})
}

func (m *Monitor) run(ctx context.Context) {
	t := time.NewTicker(pollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.poll()
		}
	}
}

func (m *Monitor) poll() {
	now, err := m.src.read()
	if err != nil {
		now = state{maxErr: maxErrorLimit}
	}
	now.maxErr = min(max(now.maxErr, 0), maxErrorLimit)

	m.mu.Lock()
	changed := !m.known || now.synced != m.state.synced || now.tai != m.state.tai
	m.state, m.known = now, true
	m.mu.Unlock()

	// A read failure is logged when it starts and when it ends, whether or
	// not the reported state changes with it.
	failed, recovered := err != nil && !m.failing, err == nil && m.failing
	m.failing = err != nil
	l := m.cfg.Logger
	attrs := []any{"synchronized", now.synced, "max_error", now.maxErr, "tai_offset", now.tai}
	switch {
	case l == nil:
	case failed:
		l.Warn("cannot read the clock state; treating the clock as unsynchronized and its TAI offset as unknown, unless configured", "error", err)
	case recovered:
		l.Info("clock state readable again", attrs...)
	case changed && err == nil:
		l.Info("clock synchronization state", attrs...)
	}
}

// Status returns whether the clock is synchronized and its maximum error,
// with the configured overrides applied.
func (m *Monitor) Status() (synced bool, maxErr time.Duration) {
	m.mu.Lock()
	synced, maxErr = m.state.synced, m.state.maxErr
	m.mu.Unlock()

	switch m.cfg.Sync {
	case SyncSynced:
		synced = true
	case SyncUnsynced:
		synced = false
	}
	if m.cfg.MaxError > 0 {
		maxErr = m.cfg.MaxError
	}
	return synced, maxErr
}

// TAIOffset returns TAI − UTC and whether it is known: the configured offset,
// or the kernel's, of which 0 means that no time daemon has set it.
func (m *Monitor) TAIOffset() (offset time.Duration, known bool) {
	if m.cfg.TAI.set {
		return m.cfg.TAI.offset, true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.tai, m.state.tai != 0
}
