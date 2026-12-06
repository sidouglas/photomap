// Package geo does offline reverse-geocoding: nearest-city lookup from an
// embedded GeoNames cities15000 dataset (CC BY 4.0, https://www.geonames.org/).
// No network — suits a private NAS. Data loads lazily on first use.
package geo

import (
	"bufio"
	"compress/gzip"
	"embed"
	"math"
	"strconv"
	"strings"
	"sync"
)

//go:embed cities.tsv.gz
//go:embed countries.tsv
var data embed.FS

type city struct {
	name, cc string
	lat, lon float64
}

var (
	once        sync.Once
	cities      []city
	countryName map[string]string
)

// maxDistSq caps how far the nearest city may be before we call it unknown.
// ~1.5° (≈165 km), so open-ocean/remote shots don't get a wrong far-away label.
const maxDistSq = 2.25

func load() {
	countryName = map[string]string{}
	if b, err := data.ReadFile("countries.tsv"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if p := strings.SplitN(line, "\t", 2); len(p) == 2 {
				countryName[p[0]] = p[1]
			}
		}
	}
	f, err := data.Open("cities.tsv.gz")
	if err != nil {
		return
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return
	}
	defer gz.Close()
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		p := strings.Split(sc.Text(), "\t")
		if len(p) < 4 {
			continue
		}
		lat, e1 := strconv.ParseFloat(p[1], 64)
		lon, e2 := strconv.ParseFloat(p[2], 64)
		if e1 != nil || e2 != nil {
			continue
		}
		cities = append(cities, city{name: p[0], cc: p[3], lat: lat, lon: lon})
	}
}

// Lookup returns "City, Country" for the nearest known city to the coordinate,
// or "" if nothing is close enough.
func Lookup(lat, lon float64) string {
	once.Do(load)
	if len(cities) == 0 {
		return ""
	}
	cosLat := math.Cos(lat * math.Pi / 180) // scale longitude by latitude
	best, bestD := -1, math.MaxFloat64
	for i := range cities {
		dlat := cities[i].lat - lat
		dlon := cities[i].lon - lon
		if dlon > 180 { // shortest way around the globe (date line)
			dlon -= 360
		} else if dlon < -180 {
			dlon += 360
		}
		dlon *= cosLat
		if d := dlat*dlat + dlon*dlon; d < bestD {
			bestD, best = d, i
		}
	}
	if best < 0 || bestD > maxDistSq {
		return ""
	}
	c := cities[best]
	if cn := countryName[c.cc]; cn != "" {
		return c.name + ", " + cn
	}
	return c.name
}
