package winble

import "slices"

// Advertisement is what a device was heard to announce during a scan.
type Advertisement struct {
	Address string // "AA:BB:CC:DD:EE:FF"
	Name    string
	RSSI    int
	// Services are lower case UUIDs.
	Services []string
}

// advertisementCache keeps what each device announced during a scan, because the
// name and the services may come in different packets.
type advertisementCache map[string]Advertisement

// merge fills in what a lacks from earlier packets. The result shares no memory
// with the cache.
func (c advertisementCache) merge(a Advertisement) Advertisement {
	known := c[a.Address]
	if a.Name == "" {
		a.Name = known.Name
	}
	services := slices.Clone(known.Services)
	for _, service := range a.Services {
		if !slices.Contains(services, service) {
			services = append(services, service)
		}
	}
	a.Services = services
	c[a.Address] = a
	a.Services = slices.Clone(services)

	return a
}
