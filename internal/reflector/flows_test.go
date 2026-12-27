//declscope:namespace light

package reflector

import (
	"net/netip"
	"testing"
	"time"
)

// TestFlowTableFirstPacket: a sweep that comes while the first packet of a flow
// is still being answered must not forget the flow, whose next packet would
// start again from 0. A flow that never gets an answer still ends.
func TestFlowTableFirstPacket(t *testing.T) {
	table := newFlowTable(Config{FlowTimeout: time.Minute}.WithDefaults())
	k := flowKey{src: netip.MustParseAddrPort("192.0.2.1:1"), dst: netip.MustParseAddrPort("192.0.2.10:862")}
	now := time.Now()
	table.receive(k, now, 0, false)
	table.expire(now)
	table.expire(now.Add(time.Minute))
	if n, _ := table.stats(); n != 1 {
		t.Fatalf("%d flows while the first packet is answered, want 1", n)
	}
	table.expire(now.Add(time.Minute + 1))
	if n, _ := table.stats(); n != 0 {
		t.Errorf("%d flows a minute later, want 0", n)
	}
}

// TestFlowTableSources: the counts by source hold nothing for sources without a
// flow, or spoofed sources would grow them for good.
func TestFlowTableSources(t *testing.T) {
	table := newFlowTable(Config{FlowTimeout: time.Minute, MaxFlowsPerSource: 2}.WithDefaults())
	now := time.Now()
	for i := range 1000 {
		for port := range uint16(3) {
			table.receive(flowKey{src: netip.AddrPortFrom(addr(i), port)}, now, 0, false)
		}
	}
	if n, overflow := table.stats(); n != 2000 || overflow != 1000 || len(table.perSource) != 1000 {
		t.Errorf("%d flows, %d overflows, %d sources", n, overflow, len(table.perSource))
	}
	table.expire(now)
	table.expire(now.Add(2 * time.Minute))
	if n, _ := table.stats(); n != 0 || len(table.perSource) != 0 {
		t.Errorf("%d flows and %d sources left", n, len(table.perSource))
	}
}
