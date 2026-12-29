package prometheus

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/qdm12/dns/v2/internal/metrics/prometheus/helpers"
	prom "github.com/qdm12/dns/v2/pkg/metrics/prometheus"
)

type counters struct {
	recordsDropped *prometheus.CounterVec
}

func newCounters(settings prom.Settings) (c *counters, err error) {
	prefix := settings.Prefix
	c = &counters{
		recordsDropped: helpers.NewCounterVec(prefix,
			"records_dropped",
			"DNS records dropped by record type, both at query and response level",
			[]string{"type"}),
	}

	if err = helpers.Register(settings.Registry, c.recordsDropped); err != nil {
		return nil, err
	}

	return c, nil
}

func (c *counters) RecordsDroppedInc(recordType string) {
	c.recordsDropped.WithLabelValues(recordType).Inc()
}
