// Package asn names the network an address belongs to, its autonomous system's number and the
// organization that runs it, from the GeoLite2-ASN database Mihomo's geodata already holds. It
// downloads nothing: without the file, lookups find nothing.
package asn

import (
	"net/netip"
	"sync"

	"github.com/oschwald/maxminddb-golang/v2"
)

// Network is an autonomous system: 13335, "Cloudflare, Inc.".
type Network struct {
	Number uint32 `maxminddb:"autonomous_system_number"`
	Org    string `maxminddb:"autonomous_system_organization"`
}

// DB looks addresses up in the database at the path its source gives. The file is opened on
// the first lookup and mapped rather than read, so that it costs the pages lookups touch.
type DB struct {
	path func() string

	mu     sync.Mutex
	reader *maxminddb.Reader
	opened string // the path reader maps
}

// New returns a DB over the file at path(), asked anew on each lookup: "" while there is none.
func New(path func() string) *DB { return &DB{path: path} }

// Lookup returns the network ip belongs to; false when the database is missing or does not
// know the address.
func (d *DB) Lookup(ip string) (Network, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return Network{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if path := d.path(); path != d.opened || d.reader == nil {
		d.closeLocked()
		if path == "" {
			return Network{}, false
		}
		reader, err := maxminddb.Open(path)
		if err != nil {
			return Network{}, false
		}
		d.reader, d.opened = reader, path
	}
	var n Network
	result := d.reader.Lookup(addr.Unmap())
	if !result.Found() || result.Decode(&n) != nil || n.Number == 0 {
		return Network{}, false
	}
	return n, true
}

// Available reports whether the database file is there to look addresses up in.
func (d *DB) Available() bool { return d.path() != "" }

// Close unmaps the database until the next lookup.
func (d *DB) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closeLocked()
}

func (d *DB) closeLocked() {
	if d.reader != nil {
		_ = d.reader.Close()
	}
	d.reader, d.opened = nil, ""
}
