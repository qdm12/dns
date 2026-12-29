package lru

import (
	"strconv"
	"strings"

	"github.com/miekg/dns"
)

type entry struct {
	key      string // from the DNS request
	expUnix  int64  // from the DNS response
	response *dns.Msg
}

func makeKey(request *dns.Msg) (key string) {
	question := request.Question[0]
	key = strings.ToLower(question.Name) + "|" +
		strconv.FormatUint(uint64(question.Qtype), 10) + "|" +
		strconv.FormatUint(uint64(question.Qclass), 10)
	return key
}

// getExpUnix returns the expiration of a response in unix seconds and
// reports whether it is cacheable at all. Positive responses keep their
// current behavior of expiring at the smallest answer TTL. NXDOMAIN and
// NODATA responses are negatively cached per RFC 2308. Any other rcode,
// such as SERVFAIL, REFUSED or NOTIMP, is never cached.
func getExpUnix(response *dns.Msg, nowUnix int64) (expUnix int64, cacheable bool) {
	switch response.Rcode {
	case dns.RcodeSuccess:
		if len(response.Answer) == 0 {
			// NODATA response.
			return negativeExpUnix(response, nowUnix)
		}
		if isEmptyResponse(response) {
			return 0, false
		}
		return positiveExpUnix(response, nowUnix), true
	case dns.RcodeNameError:
		return negativeExpUnix(response, nowUnix)
	default:
		return 0, false
	}
}

func positiveExpUnix(response *dns.Msg, nowUnix int64) (expUnix int64) {
	secondsLeft := ^uint32(0)
	for _, rr := range response.Answer {
		ttl := rr.Header().Ttl
		if ttl < secondsLeft {
			secondsLeft = ttl
		}
	}
	return nowUnix + int64(secondsLeft)
}

// negativeExpUnix returns the expiration of a negatively cached response
// (NXDOMAIN or NODATA). Per RFC 2308 section 5 its TTL is the minimum of
// the TTL of the SOA record in the authority section and that record's
// Minimum field (dns.SOA.Minttl), clamped to at least negativeTTLFloorSeconds.
// It reports cacheable false when the authority section holds no SOA.
func negativeExpUnix(response *dns.Msg, nowUnix int64) (expUnix int64, cacheable bool) {
	var soaRecord *dns.SOA
	for _, rr := range response.Ns {
		var ok bool
		soaRecord, ok = rr.(*dns.SOA)
		if ok {
			break
		}
	}
	if soaRecord == nil {
		return 0, false
	}

	// negativeTTLFloorSeconds is the smallest TTL applied to a negatively
	// cached response, so a zero-valued SOA TTL and Minimum pair does not
	// produce an entry that expires immediately.
	const negativeTTLFloorSeconds uint32 = 1
	// Both fields are uint32, so they cannot be negative.
	secondsLeft := max(min(soaRecord.Hdr.Ttl, soaRecord.Minttl), negativeTTLFloorSeconds)
	return nowUnix + int64(secondsLeft), true
}
