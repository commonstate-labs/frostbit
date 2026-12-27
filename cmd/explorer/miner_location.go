package main

import (
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/hashicorp/golang-lru/simplelru"
	maxminddb "github.com/oschwald/maxminddb-golang"
)

const minerLocationCacheSize = 4096

func minerEndpointIP(endpoint string) (netip.Addr, bool) {
	if endpoint == "" || len(endpoint) > minerVersionMaxEndpointLen {
		return netip.Addr{}, false
	}
	var ip netip.Addr
	if addr, err := netip.ParseAddrPort(endpoint); err == nil {
		if addr.Port() == 0 {
			return netip.Addr{}, false
		}
		ip = addr.Addr()
	} else {
		ip, _ = netip.ParseAddr(endpoint)
	}
	return ip.Unmap(), isPublicProbeIP(ip)
}

type minerLocationRecord struct {
	Country struct {
		Code string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
	City struct {
		Names struct {
			EN string `maxminddb:"en"`
		} `maxminddb:"names"`
	} `maxminddb:"city"`
	Location struct {
		Latitude  *float64 `maxminddb:"latitude"`
		Longitude *float64 `maxminddb:"longitude"`
	} `maxminddb:"location"`
}

                                                                                                         
type minerIPLocation struct {
	CountryCode string  `json:"country_code"`
	City        string  `json:"city"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
}

func (r minerLocationRecord) location() minerIPLocation {
	code := r.Country.Code
	if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' || code == "ZZ" {
		return minerIPLocation{}
	}
	loc := minerIPLocation{CountryCode: code}
	lat, lon := r.Location.Latitude, r.Location.Longitude
	if lat == nil || lon == nil || !(math.Abs(*lat) <= 90 && math.Abs(*lon) <= 180) {
		return loc
	}
	a, b := math.Round(*lat*10)/10, math.Round(*lon*10)/10
	if a == 0 && b == 0 {
		return loc
	}
	name := strings.TrimSpace(r.City.Names.EN)
	if len(name) > 128 || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 ||
		strings.IndexFunc(name, unicode.IsLetter) < 0 || strings.EqualFold(name, "unknown") || strings.EqualFold(name, "n/a") {
		return loc
	}
	loc.City, loc.Lat, loc.Lon = strings.Clone(name), a, b
	return loc
}

type minerLocationDB interface {
	Lookup(net.IP, any) error
	Close() error
}

                                                                                                   
type minerLocations struct {
	mu            sync.Mutex
	db            minerLocationDB
	cache         *simplelru.LRU
	distributions *boundedTTLCache[[]byte]
}

func newMinerLocations(db minerLocationDB) *minerLocations {
	cache, _ := simplelru.NewLRU(minerLocationCacheSize, nil)
	return &minerLocations{db: db, cache: cache, distributions: newBoundedTTLCache[[]byte](64, 4<<20, 2)}
}

func openMinerLocations(path string) (*minerLocations, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 256<<20 {
		return nil, fmt.Errorf("invalid miner location database file %q", path)
	}
	db, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	return newMinerLocations(db), nil
}

func (m *minerLocations) Lookup(ip netip.Addr) (minerIPLocation, error) {
	                                                                                                
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db == nil {
		return minerIPLocation{}, os.ErrClosed
	}
	if hit, ok := m.cache.Get(ip); ok {
		return hit.(minerIPLocation), nil
	}
	var record minerLocationRecord
	if err := m.db.Lookup(ip.AsSlice(), &record); err != nil {
		return minerIPLocation{}, err
	}
	loc := record.location()
	m.cache.Add(ip, loc)                                                    
	return loc, nil
}

func (m *minerLocations) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db == nil {
		return nil
	}
	err := m.db.Close()
	m.db = nil
	m.cache.Purge()
	return err
}
