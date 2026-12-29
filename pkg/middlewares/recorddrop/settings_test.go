package recorddrop

import (
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func Test_Settings_Validate(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		makeSettings func(ctrl *gomock.Controller) Settings
		expectedErr  error
	}{
		"no_drop_record_types": {
			makeSettings: func(_ *gomock.Controller) Settings {
				return Settings{}
			},
		},
		"missing_logger": {
			makeSettings: func(ctrl *gomock.Controller) Settings {
				return Settings{
					DropRecordTypes: []uint16{dns.TypeAAAA},
					Metrics:         NewMockMetrics(ctrl),
				}
			},
			expectedErr: ErrLoggerMustBeSet,
		},
		"missing_metrics": {
			makeSettings: func(ctrl *gomock.Controller) Settings {
				return Settings{
					DropRecordTypes: []uint16{dns.TypeAAAA},
					Logger:          NewMockLogger(ctrl),
				}
			},
			expectedErr: ErrMetricsMustBeSet,
		},
		"all_set": {
			makeSettings: func(ctrl *gomock.Controller) Settings {
				return Settings{
					DropRecordTypes: []uint16{dns.TypeAAAA},
					Logger:          NewMockLogger(ctrl),
					Metrics:         NewMockMetrics(ctrl),
				}
			},
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			settings := testCase.makeSettings(ctrl)

			err := settings.Validate()

			assert.ErrorIs(t, err, testCase.expectedErr)
		})
	}
}
