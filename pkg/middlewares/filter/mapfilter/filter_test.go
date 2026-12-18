package mapfilter

import (
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/miekg/dns"
	"github.com/qdm12/dns/v2/internal/local"
	"github.com/qdm12/dns/v2/pkg/middlewares/filter/update"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func Test_Filter(t *testing.T) {
	t.Parallel()

	settings := Settings{
		Update: update.Settings{
			IPs: []netip.Addr{
				netip.AddrFrom4([4]byte{2, 2, 2, 2}),
				netip.AddrFrom4([4]byte{3, 3, 3, 3}),
			},
		},
	}

	settings.Update.BlockHostnames([]string{"github.com", "google.com"})

	filter, err := New(settings)
	require.NoError(t, err)

	assert.True(t, filter.FilterRequest(&dns.Msg{
		Question: []dns.Question{
			{Name: "google.com."},
		},
	}))
	assert.False(t, filter.FilterRequest(&dns.Msg{
		Question: []dns.Question{
			{Name: "duckduckgo.com."},
		},
	}))

	blockedRecord := &dns.A{
		Hdr: dns.RR_Header{Rrtype: dns.TypeA},
		A:   net.IP{3, 3, 3, 3},
	}
	notBlockedRecord := &dns.A{
		Hdr: dns.RR_Header{Rrtype: dns.TypeA},
		A:   net.IP{7, 6, 5, 4},
	}

	partiallyBlockedResponse := &dns.Msg{
		Answer: []dns.RR{notBlockedRecord, blockedRecord},
	}
	assert.False(t, filter.FilterResponse(partiallyBlockedResponse))
	assert.Equal(t, []dns.RR{notBlockedRecord}, partiallyBlockedResponse.Answer)

	fullyBlockedResponse := &dns.Msg{
		Answer: []dns.RR{blockedRecord, blockedRecord},
	}
	assert.True(t, filter.FilterResponse(fullyBlockedResponse))

	assert.False(t, filter.FilterResponse(&dns.Msg{
		Answer: []dns.RR{
			&dns.A{
				Hdr: dns.RR_Header{Rrtype: dns.TypeA},
				A:   net.IP{7, 6, 5, 4},
			},
		},
	}))
}

// testAnswer is a response answer record: an A or AAAA record if addr is set,
// or a CNAME record pointing to cnameTarget otherwise.
type testAnswer struct {
	addr        netip.Addr
	cnameTarget string
}

func ip4(s string) testAnswer {
	return testAnswer{addr: netip.MustParseAddr(s)}
}

func ip6(s string) testAnswer {
	return testAnswer{addr: netip.MustParseAddr(s)}
}

func cname(target string) testAnswer {
	return testAnswer{cnameTarget: target}
}

func Test_Filter_FilterResponse(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		question        string
		blockedIPs      []netip.Addr
		blockedPrefixes []netip.Prefix
		privatePrefixes []netip.Prefix
		allowedHosts    []string
		answers         []testAnswer
		// expectedRemoved holds the answers expected to be taken out of the
		// response, and is left empty when the response is left untouched.
		expectedRemoved []testAnswer
		// expectedBlockedReasons holds the reason logged for each removed
		// answer, in the same order as expectedRemoved.
		expectedBlockedReasons []string
		expectedBlocked        bool
	}{
		"no_answer": {
			question:   "example.com.",
			blockedIPs: []netip.Addr{netip.MustParseAddr("3.3.3.3")},
		},
		"blocked_ip_not_allowed": {
			question:               "example.com.",
			blockedIPs:             []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:                []testAnswer{ip4("3.3.3.3")},
			expectedRemoved:        []testAnswer{ip4("3.3.3.3")},
			expectedBlockedReasons: []string{"3.3.3.3 is a blocked IPv4 address"},
			expectedBlocked:        true,
		},
		"blocked_ip_allowed": {
			question:     "example.com.",
			allowedHosts: []string{"example.com"},
			blockedIPs:   []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:      []testAnswer{ip4("3.3.3.3")},
		},
		"blocked_ip_subdomain_allowed": {
			question:     "sub.example.com.",
			allowedHosts: []string{"example.com"},
			blockedIPs:   []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:      []testAnswer{ip4("3.3.3.3")},
		},
		"blocked_ip_allowed_hostname_different": {
			question:               "sub.other.com.",
			allowedHosts:           []string{"example.com"},
			blockedIPs:             []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:                []testAnswer{ip4("3.3.3.3")},
			expectedRemoved:        []testAnswer{ip4("3.3.3.3")},
			expectedBlockedReasons: []string{"3.3.3.3 is a blocked IPv4 address"},
			expectedBlocked:        true,
		},
		"blocked_ip_allowed_case_insensitive": {
			question:     "Example.Com.",
			allowedHosts: []string{"example.com"},
			blockedIPs:   []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:      []testAnswer{ip4("3.3.3.3")},
		},
		"blocked_ipv6_allowed": {
			question:     "example.com.",
			allowedHosts: []string{"example.com"},
			blockedIPs:   []netip.Addr{netip.MustParseAddr("2001:db8::1")},
			answers:      []testAnswer{ip6("2001:db8::1")},
		},
		"blocked_prefix_not_allowed": {
			question:               "example.com.",
			blockedPrefixes:        []netip.Prefix{netip.MustParsePrefix("3.3.3.0/24")},
			answers:                []testAnswer{ip4("3.3.3.3")},
			expectedRemoved:        []testAnswer{ip4("3.3.3.3")},
			expectedBlockedReasons: []string{"3.3.3.3 belongs to the blocked IP prefix 3.3.3.0/24"},
			expectedBlocked:        true,
		},
		"blocked_prefix_allowed": {
			question:     "example.com.",
			allowedHosts: []string{"example.com"},
			blockedPrefixes: []netip.Prefix{
				netip.MustParsePrefix("3.3.3.0/24"),
			},
			answers: []testAnswer{ip4("3.3.3.3")},
		},
		"private_ip_not_blocked": {
			question:        "example.com.",
			privatePrefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
			answers:         []testAnswer{ip4("1.1.1.1")},
		},
		"private_ip_blocked": {
			question:        "example.com.",
			privatePrefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
			answers:         []testAnswer{ip4("10.0.0.1")},
			expectedRemoved: []testAnswer{ip4("10.0.0.1")},
			expectedBlockedReasons: []string{
				"10.0.0.1 is private and the question name is not local nor exempt from rebinding protection",
			},
			expectedBlocked: true,
		},
		"nothing_blocked": {
			question:   "example.com.",
			blockedIPs: []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:    []testAnswer{ip4("1.1.1.1"), ip4("8.8.8.8"), ip6("2001:db8::2")},
		},
		"partially_blocked_keeps_other_ipv4": {
			question:               "example.com.",
			blockedIPs:             []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:                []testAnswer{ip4("1.1.1.1"), ip4("3.3.3.3"), ip4("8.8.8.8")},
			expectedRemoved:        []testAnswer{ip4("3.3.3.3")},
			expectedBlockedReasons: []string{"3.3.3.3 is a blocked IPv4 address"},
		},
		"partially_blocked_keeps_ipv6": {
			question:               "example.com.",
			blockedIPs:             []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:                []testAnswer{ip4("3.3.3.3"), ip6("2001:db8::2")},
			expectedRemoved:        []testAnswer{ip4("3.3.3.3")},
			expectedBlockedReasons: []string{"3.3.3.3 is a blocked IPv4 address"},
		},
		"partially_blocked_keeps_private_ip": {
			question:        "example.com.",
			privatePrefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
			answers:         []testAnswer{ip4("10.0.0.1"), ip4("1.1.1.1")},
			expectedRemoved: []testAnswer{ip4("10.0.0.1")},
			expectedBlockedReasons: []string{
				"10.0.0.1 is private and the question name is not local nor exempt from rebinding protection",
			},
		},
		"all_blocked_mixed_families": {
			question:   "example.com.",
			blockedIPs: []netip.Addr{netip.MustParseAddr("3.3.3.3"), netip.MustParseAddr("2001:db8::1")},
			answers:    []testAnswer{ip4("3.3.3.3"), ip6("2001:db8::1")},

			expectedRemoved: []testAnswer{ip4("3.3.3.3"), ip6("2001:db8::1")},
			expectedBlockedReasons: []string{
				"3.3.3.3 is a blocked IPv4 address",
				"2001:db8::1 is a blocked IPv6 address",
			},
			expectedBlocked: true,
		},
		"cname_only": {
			question:   "example.com.",
			blockedIPs: []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:    []testAnswer{cname("blocked.example.net.")},
		},
		"cname_kept_with_partially_blocked_addresses": {
			question:               "example.com.",
			blockedIPs:             []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:                []testAnswer{cname("example.net."), ip4("3.3.3.3"), ip4("4.4.4.4")},
			expectedRemoved:        []testAnswer{ip4("3.3.3.3")},
			expectedBlockedReasons: []string{"3.3.3.3 is a blocked IPv4 address"},
		},
		"cname_kept_but_all_addresses_blocked": {
			question:               "example.com.",
			blockedIPs:             []netip.Addr{netip.MustParseAddr("3.3.3.3")},
			answers:                []testAnswer{cname("example.net."), ip4("3.3.3.3")},
			expectedRemoved:        []testAnswer{ip4("3.3.3.3")},
			expectedBlockedReasons: []string{"3.3.3.3 is a blocked IPv4 address"},
			expectedBlocked:        true,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t, len(testCase.expectedRemoved), len(testCase.expectedBlockedReasons))

			ctrl := gomock.NewController(t)
			metrics := NewMockMetrics(ctrl)
			for _, removed := range testCase.expectedRemoved {
				rrType := "A"
				if removed.addr.Is6() {
					rrType = "AAAA"
				}
				metrics.EXPECT().IPsFilteredInc(rrType)
			}
			logger := NewMockLogger(ctrl)
			for _, blockedReason := range testCase.expectedBlockedReasons {
				logger.EXPECT().Log(
					"record blocked for " + testCase.question + " because " + blockedReason)
			}

			ipv4 := map[[4]byte]struct{}{}
			ipv6 := map[[16]byte]struct{}{}
			for _, blockedIP := range testCase.blockedIPs {
				if blockedIP.Is4() {
					ipv4[blockedIP.As4()] = struct{}{}
				} else {
					ipv6[blockedIP.As16()] = struct{}{}
				}
			}
			allowedHostnames := map[string]struct{}{}
			for _, allowedHost := range testCase.allowedHosts {
				allowedHostnames[strings.ToLower(dns.Fqdn(allowedHost))] = struct{}{}
			}

			filter := &Filter{
				ipv4:              ipv4,
				ipv6:              ipv6,
				ipPrefixes:        testCase.blockedPrefixes,
				privateIPPrefixes: testCase.privatePrefixes,
				allowedHostnames:  allowedHostnames,
				localChecker:      local.New(nil),
				metrics:           metrics,
				logger:            logger,
			}

			response := &dns.Msg{
				Question: []dns.Question{{
					Name:   testCase.question,
					Qtype:  dns.TypeA,
					Qclass: dns.ClassINET,
				}},
				Answer: makeAnswers(testCase.question, testCase.answers),
			}

			blocked := filter.FilterResponse(response)

			assert.Equal(t, testCase.expectedBlocked, blocked)
			// A fully blocked response is discarded by the caller, so it is
			// left untouched, otherwise the blocked answers are removed.
			expectedAnswers := testCase.answers
			if !testCase.expectedBlocked {
				expectedAnswers = withoutAnswers(testCase.answers, testCase.expectedRemoved)
			}
			assert.Equal(t, makeAnswers(testCase.question, expectedAnswers), response.Answer)
		})
	}
}

func makeAnswers(name string, answers []testAnswer) []dns.RR {
	rrs := make([]dns.RR, 0, len(answers))
	for _, answer := range answers {
		header := dns.RR_Header{Name: name, Class: dns.ClassINET}
		switch {
		case answer.cnameTarget != "":
			header.Rrtype = dns.TypeCNAME
			rrs = append(rrs, &dns.CNAME{Hdr: header, Target: answer.cnameTarget})
		case answer.addr.Is6():
			header.Rrtype = dns.TypeAAAA
			rrs = append(rrs, &dns.AAAA{
				Hdr:  header,
				AAAA: net.IP(answer.addr.AsSlice()),
			})
		default:
			header.Rrtype = dns.TypeA
			rrs = append(rrs, &dns.A{
				Hdr: header,
				A:   net.IP(answer.addr.AsSlice()),
			})
		}
	}
	return rrs
}

func withoutAnswers(answers, removals []testAnswer) []testAnswer {
	kept := make([]testAnswer, 0, len(answers))
	remaining := slices.Clone(removals)
	for _, answer := range answers {
		if i := slices.Index(remaining, answer); i >= 0 {
			remaining = slices.Delete(remaining, i, i+1)
			continue
		}
		kept = append(kept, answer)
	}
	return kept
}

func Test_Filter_threadSafety(t *testing.T) {
	t.Parallel()

	settings := Settings{
		Update: update.Settings{
			IPs: []netip.Addr{
				netip.AddrFrom4([4]byte{2, 2, 2, 2}),
				netip.AddrFrom4([4]byte{3, 3, 3, 3}),
			},
			FqdnHostnames: []string{"github.com."},
		},
	}

	request := &dns.Msg{Question: []dns.Question{
		{Name: "google.com."},
	}}
	response := &dns.Msg{
		Answer: []dns.RR{
			&dns.A{
				Hdr: dns.RR_Header{Rrtype: dns.TypeA},
				A:   net.IP{2, 2, 2, 2},
			},
		},
	}

	filter, err := New(settings)
	require.NoError(t, err)

	startWg := new(sync.WaitGroup)
	endWg := new(sync.WaitGroup)

	const parallelism = 1000
	startWg.Add(parallelism)
	endWg.Add(parallelism)
	for range parallelism {
		go func() {
			defer endWg.Done()
			startWg.Done()
			startWg.Wait()
			_ = filter.FilterRequest(request)
			_ = filter.FilterResponse(response)
		}()
	}

	endWg.Wait()
}
