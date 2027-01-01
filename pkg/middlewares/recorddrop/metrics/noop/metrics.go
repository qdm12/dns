// Package noop defines a No-op metric implementation for the record drop middleware.
package noop

type Metrics struct{}

func New() (metrics *Metrics) {
	return new(Metrics)
}

func (m *Metrics) RecordsDroppedInc(string) {}
