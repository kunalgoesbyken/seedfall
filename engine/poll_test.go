package engine

import (
	"testing"

	"github.com/tetratelabs/wazero/api"
	fsapi "github.com/tetratelabs/wazero/experimental/sys"
)

type memoryModule struct {
	api.Module
	mem *fakeMemory
}

func (m memoryModule) Memory() api.Memory { return m.mem }

func TestReadSubscriptionsRejectsACountThatOverflowsTheByteSize(t *testing.T) {
	w := &world{}
	m := memoryModule{mem: &fakeMemory{b: make([]byte, 4*subscriptionSize)}}
	subs, ok := w.readSubscriptions(m, 0, 4, nil)
	if !ok || len(subs) != 4 {
		t.Fatalf("four subscriptions: %d, %v", len(subs), ok)
	}
	wraps := uint32(1<<32/subscriptionSize + 1)
	if wraps*subscriptionSize > uint32(len(m.mem.b)) {
		t.Fatalf("count %d does not wrap to a readable size", wraps)
	}
	if subs, ok := w.readSubscriptions(m, 0, wraps, nil); ok || subs != nil {
		t.Fatalf("a count of %d read %d subscriptions, want errnoFault", wraps, len(subs))
	}
}

func TestNetFileReportsAResetAsECONNRESETThenEPIPE(t *testing.T) {
	f := connected(t, Range{ms(1), ms(1)})
	f.w.net.drop(f.server)
	f.w.now += int64(ms(1))
	file := &netFile{w: f.w, inst: f.client, id: f.conn}
	buf := make([]byte, 4)
	steps := []struct {
		name  string
		do    func() (int, fsapi.Errno)
		errno uint64
	}{
		{"read", func() (int, fsapi.Errno) { return file.Read(buf) }, errnoConnReset},
		{"write after the read", func() (int, fsapi.Errno) { return file.Write(buf) }, errnoPipe},
	}
	for _, s := range steps {
		f.w.net.errno = 0
		if _, errno := s.do(); errno != fsapi.EIO || f.w.net.errno != s.errno {
			t.Errorf("%s: errno %v with wasi errno %d, want EIO carrying %d", s.name, errno, f.w.net.errno, s.errno)
		}
	}
}
