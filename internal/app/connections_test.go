package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/model"
)

func TestConnectionSort(t *testing.T) {
	a := model.Connection{ID: "a", Download: 1024, Upload: 2, Start: time.Unix(2, 0), Rule: "DOMAIN", Chains: []string{"z"}, Metadata: model.ConnectionMetadata{Host: "a.example", Network: "udp"}}
	b := model.Connection{ID: "b", Download: 99, Upload: 11, Start: time.Unix(10, 0), Rule: "MATCH", Chains: []string{"a"}, Metadata: model.ConnectionMetadata{Host: "b.example", Network: "tcp"}}
	for column, first := range map[string]string{"host": "a", "type": "b", "rule": "a", "chains": "b", "down": "b", "up": "a", "duration": "b"} {
		for _, desc := range []bool{false, true} {
			rows := filterSortConnections([]model.Connection{a, b}, connectionQuery{sort: ui.SortOrder{Column: column, Descending: desc}, search: "example"})
			if (rows[0].ID == first) == desc {
				t.Errorf("%s descending=%v first=%s", column, desc, rows[0].ID)
			}
		}
	}
	if rows := filterSortConnections([]model.Connection{a, b}, connectionQuery{search: "b.example"}); len(rows) != 1 || rows[0].ID != "b" {
		t.Fatalf("filtered rows = %v", rows)
	}
}

func TestConnectionSortByRate(t *testing.T) {
	conns := func() []model.Connection {
		return []model.Connection{
			{ID: "unknown", Download: 9 << 20, Upload: 9 << 20},
			{ID: "idle", RateKnown: true},
			{ID: "download", RateKnown: true, DownloadRate: 300, UploadRate: 1},
			{ID: "upload", RateKnown: true, DownloadRate: 2, UploadRate: 200},
		}
	}
	for column, want := range map[string][]string{
		"down-rate": {"download", "upload", "idle", "unknown"},
		"up-rate":   {"upload", "download", "idle", "unknown"},
	} {
		for _, desc := range []bool{true, false} {
			var got []string
			for _, c := range filterSortConnections(conns(), connectionQuery{sort: ui.SortOrder{Column: column, Descending: desc}}) {
				got = append(got, c.ID)
			}
			if !desc {
				slices.Reverse(got)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s descending=%v: got %v, want %v (listed fastest first)", column, desc, got, want)
			}
		}
	}
}

func TestMeasureConnRates(t *testing.T) {
	a := &App{}
	start := time.Now()
	// snapshot measures connection id at the given time after start and returns it as filled in.
	snapshot := func(after time.Duration, id string, down, up int64) model.Connection {
		conns := []model.Connection{{ID: id, Download: down, Upload: up}}
		a.measureConnRates(conns, start.Add(after))
		return conns[0]
	}
	want := func(step string, c model.Connection, known bool, down, up int64) {
		t.Helper()
		if c.RateKnown != known || c.DownloadRate != down || c.UploadRate != up {
			t.Errorf("%s: known=%v down=%d up=%d, want %v %d %d", step, c.RateKnown, c.DownloadRate, c.UploadRate, known, down, up)
		}
	}

	want("first snapshot", snapshot(0, "a", 1000, 100), false, 0, 0)
	want("divided by the time that passed", snapshot(1500*time.Millisecond, "a", 4000, 400), true, 2000, 200)
	want("a snapshot right after keeps the rates", snapshot(1600*time.Millisecond, "a", 4100, 400), true, 2000, 200)
	want("and is not measured from", snapshot(2500*time.Millisecond, "a", 5000, 400), true, 1000, 0)
	want("totals that went back", snapshot(3500*time.Millisecond, "a", 10, 10), true, 0, 0)
	want("after a long gap", snapshot(time.Minute, "a", 9<<20, 9<<20), false, 0, 0)
	want("measured again after it", snapshot(time.Minute+time.Second, "a", 9<<20+500, 9<<20), true, 500, 0)
	want("a connection not seen before", snapshot(time.Minute+2*time.Second, "b", 700, 7), false, 0, 0)
	if len(a.connUsage) != 1 {
		t.Errorf("%d connections remembered, want only the open one", len(a.connUsage))
	}
}

func TestClosedConnectionsHaveNoRate(t *testing.T) {
	a := &App{}
	a.reconcileConnections([]model.Connection{{ID: "a", Download: 4000, DownloadRate: 2000, UploadRate: 200, RateKnown: true}})
	a.reconcileConnections(nil)
	if len(a.ClosedConns) != 1 {
		t.Fatalf("%d closed connections, want 1", len(a.ClosedConns))
	}
	if c := a.ClosedConns[0]; c.RateKnown || c.DownloadRate != 0 || c.UploadRate != 0 || c.Download != 4000 {
		t.Errorf("a closed connection should keep its totals only: %+v", c)
	}
}

func TestConnectionRuleTarget(t *testing.T) {
	for _, tc := range []struct{ host, ip, kind, pattern string }{
		{"Example.COM.", "192.0.2.4", "domain", "example.com"},
		{"192.0.2.1", "", "ip_cidr", "192.0.2.1/32"},
		{"", "2001:db8::1", "ip_cidr", "2001:db8::1/128"},
		{"bad,host", "192.0.2.4", "ip_cidr", "192.0.2.4/32"},
		{"", "", "", ""},
	} {
		k, p := ConnectionRuleTarget(model.ConnectionMetadata{Host: tc.host, DestinationIP: tc.ip})
		if k != tc.kind || p != tc.pattern {
			t.Errorf("%q %q: got %s %s", tc.host, tc.ip, k, p)
		}
	}
}
