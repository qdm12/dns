package mapfilter

import (
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/miekg/dns"
)

// FilterResponse removes the blocked A and AAAA records from the response,
// in place. It returns true only if all the A and AAAA records of the response
// are blocked, in which case the caller must discard the response.
// It returns false if no record is blocked, or if at least one record is not
// blocked, in which case the blocked records have been removed.
func (m *Filter) FilterResponse(response *dns.Msg) (blocked bool) {
	m.updateLock.RLock()
	defer m.updateLock.RUnlock()

	nameIsLocal, nameIsAllowed, nameCanBeRebinded := m.nameFlags(response)

	// Kept answers stays nil until a blocked record is found, so a response
	// with nothing blocked is left untouched, which also keeps responses
	// shared between goroutines free of data races.
	var keptAnswers []dns.RR
	var addressRecords, blockedRecords int

	for i, rr := range response.Answer {
		rrtype, blockedReason := m.recordBlockedReason(rr,
			nameIsLocal, nameIsAllowed, nameCanBeRebinded)
		if rrtype != "" {
			addressRecords++
		}

		if blockedReason == "" {
			if keptAnswers != nil {
				keptAnswers = append(keptAnswers, rr)
			}
			continue
		}

		if keptAnswers == nil {
			keptAnswers = make([]dns.RR, 0, len(response.Answer))
			keptAnswers = append(keptAnswers, response.Answer[:i]...)
		}
		blockedRecords++
		m.metrics.IPsFilteredInc(rrtype)
		m.logger.Log("record blocked for " + rr.Header().Name + " because " + blockedReason)
	}

	if blockedRecords == 0 {
		return false
	}
	if blockedRecords == addressRecords {
		// Nothing is left to answer with, so the whole response is blocked.
		return true
	}
	response.Answer = keptAnswers

	return false
}

// nameFlags returns the flags based on the question name of the response, used
// to filter its answer records. The response contains the first question of the
// request.
func (m *Filter) nameFlags(response *dns.Msg) (nameIsLocal, nameIsAllowed, nameCanBeRebinded bool) {
	if len(response.Question) != 1 {
		return false, false, false
	}

	name := response.Question[0].Name
	nameIsLocal = m.localChecker.IsFQDNLocal(name)
	nameIsAllowed = m.isFQDNAllowed(strings.ToLower(name))
	_, nameCanBeRebinded = m.allowRebindNames[name]
	if nameCanBeRebinded || len(m.allowRebindParents) == 0 {
		return nameIsLocal, nameIsAllowed, nameCanBeRebinded
	}

	labels := dns.SplitDomainName(name)
	for i := range slices.Backward(labels) {
		parent := dns.Fqdn(strings.Join(labels[i:], "."))
		if _, ok := m.allowRebindParents[parent]; ok {
			nameCanBeRebinded = true
			break
		}
	}

	return nameIsLocal, nameIsAllowed, nameCanBeRebinded
}

// recordBlockedReason returns the DNS record type string of an answer record,
// which is left empty for record types other than A and AAAA since they are the
// only ones filtered for now. The returned blocked reason is empty when the
// record is not blocked.
func (m *Filter) recordBlockedReason(rr dns.RR,
	nameIsLocal, nameIsAllowed, nameCanBeRebinded bool,
) (rrtype, blockedReason string) {
	header := rr.Header()
	switch header.Rrtype {
	case dns.TypeA:
		ipv4Record := rr.(*dns.A) //nolint:forcetypeassert
		return dns.TypeToString[dns.TypeA], m.isIPBlocked(ipv4Record.A,
			nameIsLocal, nameIsAllowed, nameCanBeRebinded)
	case dns.TypeAAAA:
		ipv6Record := rr.(*dns.AAAA) //nolint:forcetypeassert
		return dns.TypeToString[dns.TypeAAAA], m.isIPBlocked(ipv6Record.AAAA,
			nameIsLocal, nameIsAllowed, nameCanBeRebinded)
	default:
		return "", ""
	}
}

func (m *Filter) isFQDNAllowed(fqdnName string) (allowed bool) {
	for allowedHostname := range m.allowedHostnames {
		if fqdnName == allowedHostname || strings.HasSuffix(fqdnName, "."+allowedHostname) {
			return true
		}
	}
	return false
}

func (m *Filter) isIPBlocked(ip net.IP,
	nameIsLocal, nameIsAllowed, nameCanBeRebinded bool,
) (blockedReason string) {
	var netIP netip.Addr
	if ip.To4() != nil {
		netIP = netip.AddrFrom4([4]byte(ip.To4()))
	} else {
		netIP = netip.AddrFrom16([16]byte(ip.To16()))
	}

	// The IP blocklists do not apply to manually unblocked hostnames.
	if !nameIsAllowed {
		blockedReason = m.isIPInBlocklists(ip, netIP)
		if blockedReason != "" {
			return blockedReason
		}
	}
	return m.isPrivateIPBlocked(netIP, nameIsLocal, nameCanBeRebinded)
}

func (m *Filter) isIPInBlocklists(ip net.IP, netIP netip.Addr) (blockedReason string) {
	if ip.To4() != nil {
		ipBytes := [4]byte(ip.To4())
		_, blocked := m.ipv4[ipBytes]
		if blocked {
			return ip.String() + " is a blocked IPv4 address"
		}
	} else {
		ipBytes := [16]byte(ip.To16())
		_, blocked := m.ipv6[ipBytes]
		if blocked {
			return ip.String() + " is a blocked IPv6 address"
		}
	}

	for _, ipPrefix := range m.ipPrefixes {
		if ipPrefix.Contains(netIP) {
			return netIP.String() + " belongs to the blocked IP prefix " + ipPrefix.String()
		}
	}
	return ""
}

func (m *Filter) isPrivateIPBlocked(netIP netip.Addr,
	nameIsLocal, nameCanBeRebinded bool,
) (blockedReason string) {
	// Only run the rebinding protection on non-local question names
	// which are also not exempt from rebinding protection.
	if nameIsLocal || nameCanBeRebinded {
		return ""
	}

	for _, ipPrefix := range m.privateIPPrefixes {
		if ipPrefix.Contains(netIP) {
			return netIP.String() + " is private and the question name is not local nor exempt from rebinding protection"
		}
	}
	return ""
}
