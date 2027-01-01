package config

import (
	"testing"

	"github.com/miekg/dns"
	"github.com/qdm12/gosettings/reader"
	"github.com/qdm12/gosettings/reader/sources/env"
	"github.com/stretchr/testify/assert"
)

func Test_readRecordTypes(t *testing.T) {
	t.Parallel()

	const key = "DROP_RECORD_TYPES"

	testCases := map[string]struct {
		environ          []string
		expected         []uint16
		expectedErrorSub string
	}{
		"unset": {},
		"single_lowercase": {
			environ:  []string{"DROP_RECORD_TYPES=aaaa"},
			expected: []uint16{dns.TypeAAAA},
		},
		"list": {
			environ:  []string{"DROP_RECORD_TYPES=AAAA,TXT"},
			expected: []uint16{dns.TypeAAAA, dns.TypeTXT},
		},
		"spaces_between_items": {
			environ:  []string{"DROP_RECORD_TYPES= aaaa , txt "},
			expected: []uint16{dns.TypeAAAA, dns.TypeTXT},
		},
		"unknown_record_type": {
			environ:          []string{"DROP_RECORD_TYPES=AAAA,FOO"},
			expectedErrorSub: `unknown record type "foo"`,
		},
		"numeric_record_type_form": {
			environ:          []string{"DROP_RECORD_TYPES=TYPE65"},
			expectedErrorSub: `unknown record type "type65"`,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			settingsReader := reader.New(reader.Settings{
				Sources: []reader.Source{env.New(env.Settings{Environ: testCase.environ})},
			})

			recordTypes, err := readRecordTypes(settingsReader, key)

			if testCase.expectedErrorSub != "" {
				assert.ErrorContains(t, err, testCase.expectedErrorSub)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, testCase.expected, recordTypes)
		})
	}
}
