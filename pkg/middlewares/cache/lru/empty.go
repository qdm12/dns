package lru

import "github.com/miekg/dns"

// isEmptyResponse reports whether the response carries answer records
// and all of them are records without data, such as an A record with a
// nil address. Such synthetic responses are not cacheable. A response
// with no answer section is not reported empty here: that is a NODATA
// response, handled by negative caching separately.
func isEmptyResponse(response *dns.Msg) (empty bool) {
	if len(response.Answer) == 0 {
		return false
	}

	for _, rr := range response.Answer {
		if !isRREmpty(rr) {
			return false
		}
	}
	return true
}

func isRREmpty(rr dns.RR) (empty bool) {
	rrType := rr.Header().Rrtype
	switch rrType {
	// TODO add more DNS record types
	case dns.TypeA:
		return isAEmpty(rr)
	case dns.TypeAAAA:
		return isAAAAEmpty(rr)
	case dns.TypeTXT:
		return isTXTEmpty(rr)
	default:
		return false
	}
}

func isAEmpty(rr dns.RR) (empty bool) {
	record := rr.(*dns.A) //nolint:forcetypeassert
	return record.A == nil
}

func isAAAAEmpty(rr dns.RR) (empty bool) {
	record := rr.(*dns.AAAA) //nolint:forcetypeassert
	return record.AAAA == nil
}

func isTXTEmpty(rr dns.RR) (empty bool) {
	record := rr.(*dns.TXT) //nolint:forcetypeassert
	for _, txt := range record.Txt {
		if txt != "" {
			return false
		}
	}
	return true
}
