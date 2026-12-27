package main

import (
	"errors"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/golang-lru/simplelru"
)

type testMinerLocationDB struct {
	calls, closes int
	err           error
	record        minerLocationRecord
	lookup        func(net.IP) minerLocationRecord
}

func (db *testMinerLocationDB) Lookup(ip net.IP, out any) error {
	db.calls++
	if db.lookup != nil {
		*out.(*minerLocationRecord) = db.lookup(ip)
	} else {
		*out.(*minerLocationRecord) = db.record
	}
	return db.err
}

func (db *testMinerLocationDB) Close() error { db.closes++; return nil }

func newTestMinerLocations(t testing.TB) (*minerLocations, *testMinerLocationDB) {
	t.Helper()
	db := &testMinerLocationDB{}
	db.record.Country.Code = "US"
	m := newMinerLocations(db)
	t.Cleanup(func() { _ = m.Close() })
	return m, db
}

func TestMinerEndpointIP(t *testing.T) {
	for _, ep := range []string{"8.8.8.8", "8.8.8.8:19000", "[::ffff:8.8.8.8]:443", "::ffff:8.8.8.8"} {
		if ip, ok := minerEndpointIP(ep); !ok || ip.String() != "8.8.8.8" {
			t.Errorf("expected normalized public IPv4 for %s, got %s", ep, ip)
		}
	}
	for _, ep := range []string{"2606:4700:4700::1111", "[2606:4700:4700::1111]:19000"} {
		if ip, ok := minerEndpointIP(ep); !ok || ip.String() != "2606:4700:4700::1111" {
			t.Errorf("expected IPv6 for %s, got %s", ep, ip)
		}
	}
	for _, ep := range []string{"", "8.8.8.8:0", "8.8.8.8:99999", "8.8.8.8:abc", "node.example:19000",
		"https://8.8.8.8:443", "10.0.0.1", "127.0.0.1:19000", "192.0.2.1", "100.64.1.2:80",
		"[::ffff:10.0.0.1]:19000", "[2606:4700:4700::1111%eth0]:80", "2001:db8::1", "[::1]:80"} {
		if _, ok := minerEndpointIP(ep); ok {
			t.Errorf("unexpected public endpoint %q", ep)
		}
	}
}

func testCityRecord(country, name string, lat, lon float64) minerLocationRecord {
	var r minerLocationRecord
	r.Country.Code, r.City.Names.EN = country, name
	r.Location.Latitude, r.Location.Longitude = &lat, &lon
	return r
}

func TestMinerLocationCoordinatesAndNames(t *testing.T) {
	for _, tc := range []struct {
		lat, lon, wantLat, wantLon float64
	}{
		{0, -72.56, 0, -72.6}, {81.766, 0, 81.8, 0}, {90, 180, 90, 180}, {-90, -180, -90, -180},
	} {
		got := testCityRecord("CA", "  Montréal  ", tc.lat, tc.lon).location()
		if got != (minerIPLocation{CountryCode: "CA", City: "Montréal", Lat: tc.wantLat, Lon: tc.wantLon}) {
			t.Fatalf("bad coordinates: %+v", got)
		}
	}
	for _, tc := range [][2]float64{{0, 0}, {0.02, -0.02}, {90.01, 10}, {-90.01, 15}, {1, -180.1}, {1, 180.1}, {math.NaN(), 0}, {0, math.Inf(1)}} {
		if got := testCityRecord("CA", "Montréal", tc[0], tc[1]).location(); got != (minerIPLocation{CountryCode: "CA"}) {
			t.Fatalf("bad coordinates leaked: %+v", got)
		}
	}
	r := testCityRecord("CA", "Montréal", 10, 10)
	for _, name := range []string{"", "?", "n/a", "Unknown", "a\x00b", "a\xff", strings.Repeat("x", 129)} {
		r.City.Names.EN = name
		if got := r.location(); got != (minerIPLocation{CountryCode: "CA"}) {
			t.Fatalf("bad name %q: %+v", name, got)
		}
	}
	r.City.Names.EN = strings.Repeat("x", 128)
	if len(r.location().City) != 128 {
		t.Fatal("valid 128-byte city dropped")
	}
	missingLat, missingLon := r, r
	missingLat.Location.Latitude = nil
	missingLon.Location.Longitude = nil
	if missingLat.location().City != "" || missingLon.location().City != "" {
		t.Fatal("missing coordinates must not be treated as zero")
	}
	r.Country.Code = "ZZ"
	if r.location() != (minerIPLocation{}) {
		t.Fatal("invalid country leaked")
	}
}

func TestMinerLocationCacheBoundAndMisses(t *testing.T) {
	m, db := newTestMinerLocations(t)
	m.cache, _ = simplelru.NewLRU(2, nil)
	a, b, c := netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("2606:4700:4700::1111")
	db.err = errors.New("read failed")
	if _, err := m.Lookup(a); err == nil || m.cache.Len() != 0 {
		t.Fatal("unexpectedly cached database error")
	}
	db.err = nil
	if loc, err := m.Lookup(a); err != nil || loc.CountryCode != "US" || m.cache.Len() != 1 {
		t.Fatalf("retry failed: %+v", loc)
	}
	db.record = minerLocationRecord{}
	for range 2 {
		if loc, err := m.Lookup(b); err != nil || loc.CountryCode != "" {
			t.Fatal("unexpected location for missing record")
		}
	}
	if db.calls != 3 || m.cache.Len() != 2 {
		t.Fatalf("miss not cached, lookups=%d", db.calls)
	}
	m.Lookup(a)
	db.record.Country.Code = "HK"
	if loc, err := m.Lookup(c); err != nil || loc.CountryCode != "HK" {
		t.Fatalf("expected HK, got %+v (%v)", loc, err)
	}
	if db.calls != 4 || m.cache.Len() != 2 || m.cache.Contains(b) || !m.cache.Contains(a) {
		t.Fatal("expected least recently used IP to be evicted")
	}
}

func TestMinerLocationConcurrentLookupAndClose(t *testing.T) {
	m, db := newTestMinerLocations(t)
	ip := netip.MustParseAddr("8.8.8.8")
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if loc, err := m.Lookup(ip); err != nil || loc.CountryCode != "US" {
				t.Errorf("unexpected result %+v (%v)", loc, err)
			}
		})
	}
	wg.Wait()
	wg.Go(func() { _ = m.Close() })
	wg.Go(func() { m.Lookup(ip) })
	wg.Wait()
	_ = m.Close()
	if _, err := m.Lookup(ip); err == nil || db.calls != 1 || db.closes != 1 || m.cache.Len() != 0 {
		t.Fatalf("unexpected lifecycle: reads=%d closes=%d", db.calls, db.closes)
	}
}

func TestMinerLocationUnavailableDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "city.mmdb")
	for _, content := range []string{"", "not MMDB"} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if db, err := openMinerLocations(path); db != nil || err == nil {
			t.Fatal("corrupt database should disable location lookup")
		}
	}
}
