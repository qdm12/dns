package filter

import (
	"net"
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func Test_handler_ServeDNS(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		// makeRequest returns the request to serve.
		makeRequest func() *dns.Msg
		// makeUpstreamResponse returns the response the wrapped handler writes.
		makeUpstreamResponse func(request *dns.Msg) *dns.Msg
		// makeFilter returns a filter configured to behave like a given
		// filtering outcome of the request and of the upstream response.
		makeFilter func(ctrl *gomock.Controller,
			request, upstreamResponse *dns.Msg) Filter
		// makeExpectedResponse returns the response expected to be written.
		makeExpectedResponse func(request *dns.Msg) *dns.Msg
	}{
		"request_blocked": {
			makeRequest: newRequest,
			makeUpstreamResponse: func(request *dns.Msg) *dns.Msg {
				return newAnswerResponse(request, "1.1.1.1", "3.3.3.3")
			},
			makeFilter: func(ctrl *gomock.Controller, request, _ *dns.Msg) Filter {
				filter := NewMockFilter(ctrl)
				filter.EXPECT().FilterRequest(request).Return(true)
				return filter
			},
			makeExpectedResponse: newRefusedResponse,
		},
		"nothing_blocked": {
			makeRequest: newRequest,
			makeUpstreamResponse: func(request *dns.Msg) *dns.Msg {
				return newAnswerResponse(request, "1.1.1.1", "3.3.3.3")
			},
			makeFilter: func(ctrl *gomock.Controller, request, upstreamResponse *dns.Msg) Filter {
				filter := NewMockFilter(ctrl)
				filter.EXPECT().FilterRequest(request).Return(false)
				filter.EXPECT().FilterResponse(upstreamResponse).Return(false)
				return filter
			},
			makeExpectedResponse: func(request *dns.Msg) *dns.Msg {
				return newAnswerResponse(request, "1.1.1.1", "3.3.3.3")
			},
		},
		"partially_blocked": {
			makeRequest: newRequest,
			makeUpstreamResponse: func(request *dns.Msg) *dns.Msg {
				return newAnswerResponse(request, "1.1.1.1", "3.3.3.3")
			},
			makeFilter: func(ctrl *gomock.Controller, request, upstreamResponse *dns.Msg) Filter {
				filter := NewMockFilter(ctrl)
				filter.EXPECT().FilterRequest(request).Return(false)
				filter.EXPECT().FilterResponse(upstreamResponse).DoAndReturn(
					func(response *dns.Msg) (blocked bool) {
						response.Answer = response.Answer[:1]
						return false
					})
				return filter
			},
			// Only the non-blocked answer is expected to be written.
			makeExpectedResponse: func(request *dns.Msg) *dns.Msg {
				return newAnswerResponse(request, "1.1.1.1")
			},
		},
		"fully_blocked": {
			makeRequest: newRequest,
			makeUpstreamResponse: func(request *dns.Msg) *dns.Msg {
				return newAnswerResponse(request, "3.3.3.3")
			},
			makeFilter: func(ctrl *gomock.Controller, request, upstreamResponse *dns.Msg) Filter {
				filter := NewMockFilter(ctrl)
				filter.EXPECT().FilterRequest(request).Return(false)
				filter.EXPECT().FilterResponse(upstreamResponse).Return(true)
				return filter
			},
			makeExpectedResponse: newRefusedResponse,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			request := testCase.makeRequest()
			upstreamResponse := testCase.makeUpstreamResponse(request)
			filter := testCase.makeFilter(ctrl, request, upstreamResponse)

			writer := NewMockResponseWriter(ctrl)
			writer.EXPECT().WriteMsg(testCase.makeExpectedResponse(request))

			upstream := dns.HandlerFunc(func(w dns.ResponseWriter, _ *dns.Msg) {
				_ = w.WriteMsg(upstreamResponse)
			})
			middleware, err := New(Settings{Filter: filter})
			require.NoError(t, err)

			middleware.Wrap(upstream).ServeDNS(writer, request)
		})
	}
}

func newRequest() *dns.Msg {
	return &dns.Msg{
		MsgHdr: dns.MsgHdr{Id: 4520},
		Question: []dns.Question{{
			Name:   "example.com.",
			Qtype:  dns.TypeA,
			Qclass: dns.ClassINET,
		}},
	}
}

// newAnswerResponse returns a response to the request, with an IPv4 answer
// record per given address, in order.
func newAnswerResponse(request *dns.Msg, addresses ...string) *dns.Msg {
	answers := make([]dns.RR, 0, len(addresses))
	for _, address := range addresses {
		answers = append(answers, &dns.A{
			Hdr: dns.RR_Header{
				Name:   "example.com.",
				Rrtype: dns.TypeA,
				Class:  dns.ClassINET,
				Ttl:    30,
			},
			A: net.ParseIP(address),
		})
	}

	response := new(dns.Msg).SetReply(request)
	response.Answer = answers

	return response
}

func newRefusedResponse(request *dns.Msg) *dns.Msg {
	response := new(dns.Msg).SetRcode(request, dns.RcodeRefused)
	// Set by the middleware, see internal/dnsmsg.
	response.RecursionAvailable = true
	response.Compress = true
	return response
}
