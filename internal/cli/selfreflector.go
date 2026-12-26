package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"

	"github.com/Akkanbe/gotwamp/internal/clock"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
)

// selfReflector is a reflector for TWAMP Full and TWAMP Light in this
// process, which answers on a loopback address only.
type selfReflector struct {
	// control is the TWAMP-Control port, light the UDP port of TWAMP Light.
	//
	//declscope:shared // selftest measures against them
	control, light netip.AddrPort
	stop           context.CancelFunc
	serving        sync.WaitGroup
	mu             sync.Mutex
	err            error
}

// startSelfReflector starts a reflector on ports that the kernel chooses, on
// the first loopback address this host has.
//
//declscope:shared // selftest starts one
func startSelfReflector() (*selfReflector, error) {
	var errs []error
	for _, addr := range loopbacks {
		r, err := listenSelf(addr)
		if err == nil {
			return r, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

// loopbacks are the addresses to use, in the order of preference.
//
//declscope:shared // the local checks of the doctor use the same addresses
var loopbacks = []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()}

func listenSelf(addr netip.Addr) (*selfReflector, error) {
	ctx, stop := context.WithCancel(context.Background())
	mon := clock.NewMonitor(clock.Config{})
	deps := reflector.Deps{Clock: mon.Status}
	light, err := reflector.ListenLight(reflector.Config{Listeners: []netip.AddrPort{netip.AddrPortFrom(addr, 0)}}, deps)
	if err != nil {
		stop()
		return nil, fmt.Errorf("start the TWAMP Light reflector: %w", err)
	}
	fail := func(err error) (*selfReflector, error) {
		stop()
		return nil, errors.Join(fmt.Errorf("start the TWAMP-Control server: %w", err), light.Close())
	}
	full, err := reflector.NewFull(reflector.FullConfig{}, deps)
	if err != nil {
		return fail(err)
	}
	srv, err := server.New(server.Config{}, full, nil)
	if err != nil {
		return fail(err)
	}
	ln, err := net.Listen("tcp", netip.AddrPortFrom(addr, 0).String())
	if err != nil {
		return fail(err)
	}
	mon.Start(ctx)
	r := &selfReflector{control: ln.Addr().(*net.TCPAddr).AddrPort(), light: light.Addrs()[0], stop: stop}
	r.serving.Go(func() { r.ended(light.Serve(ctx)) })
	r.serving.Go(func() { r.ended(srv.Serve(ctx, ln)) })
	return r, nil
}

func (r *selfReflector) ended(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = errors.Join(r.err, err)
}

// close ends the reflector. Its sockets are closed and its goroutines gone
// when it returns, with the first failure of the reflector.
//
//declscope:shared // selftest ends it
func (r *selfReflector) close() error {
	r.stop()
	r.serving.Wait()
	return r.err
}
