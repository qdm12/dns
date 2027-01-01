package config

import (
	"fmt"
	"strings"

	"github.com/miekg/dns"
	"github.com/qdm12/gosettings/reader"
)

// readRecordTypes reads a comma separated list of DNS record type names,
// for example AAAA,TXT, from the given reader key in environment variable
// format. Record type names are case-insensitive.
func readRecordTypes(reader *reader.Reader, key string) (recordTypes []uint16, err error) {
	names := reader.CSV(key)
	for _, name := range names {
		// The reader trims the spaces of the entire CSV value only, so trim
		// the spaces of each name, allowing AAAA,TXT with or without spaces.
		name = strings.TrimSpace(name)
		recordType, ok := dns.StringToType[strings.ToUpper(name)]
		if !ok {
			return nil, fmt.Errorf("reading %s setting: unknown record type %q", key, name)
		}
		recordTypes = append(recordTypes, recordType)
	}

	return recordTypes, nil
}
