package recorddrop

import (
	"errors"
	"fmt"
)

type Settings struct {
	// DropRecordTypes contains the DNS record types that must never be
	// answered. A query for one of these types is answered with NODATA
	// (NOERROR rcode and no answer records) without being forwarded
	// upstream, and records of these types are removed from responses.
	// When left empty the middleware is a no-op.
	DropRecordTypes []uint16
	Logger          Logger
	Metrics         Metrics
}

var (
	ErrLoggerMustBeSet  = errors.New("logger must be set")
	ErrMetricsMustBeSet = errors.New("metrics must be set")
)

func (s *Settings) Validate() (err error) {
	if len(s.DropRecordTypes) == 0 {
		return nil
	}

	if s.Logger == nil {
		return fmt.Errorf("%w", ErrLoggerMustBeSet)
	}
	if s.Metrics == nil {
		return fmt.Errorf("%w", ErrMetricsMustBeSet)
	}

	return nil
}
