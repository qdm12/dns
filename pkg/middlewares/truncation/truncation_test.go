package truncation

import (
	"fmt"
	"net"
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const testDomain = "example.com."

// newTestRequest returns a query for the test domain, with an OPT
// record advertising the given UDP payload size, or without one when
// the size is zero.
func newTestRequest(udpPayloadSize uint16) *dns.Msg {
	request := &dns.Msg{
		MsgHdr: dns.MsgHdr{Id: 1234, RecursionDesired: true},
		Question: []dns.Question{{
			Name:   testDomain,
			Qtype:  dns.TypeA,
			Qclass: dns.ClassINET,
		}},
	}
	if udpPayloadSize > 0 {
		request.SetEdns0(udpPayloadSize, false)
	}
	return request
}

// newTestResponse returns an answer for the test domain with the given
// number of A records. With 32 records the packed response exceeds 512
// bytes while fitting within 1232 bytes, the UDP payload size this
// server advertises.
func newTestResponse(answerCount uint) *dns.Msg {
	answers := make([]dns.RR, 0, answerCount)
	for i := range answerCount {
		answers = append(answers, &dns.A{
			Hdr: dns.RR_Header{
				Name:   testDomain,
				Rrtype: dns.TypeA,
				Class:  dns.ClassINET,
				Ttl:    60,
			},
			A: net.IP{3, 110, 160, byte(i)},
		})
	}

	return &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:                 1234,
			Response:           true,
			RecursionDesired:   true,
			RecursionAvailable: true,
		},
		Compress: true,
		Question: newTestRequest(0).Question,
		Answer:   answers,
	}
}

func requirePackedSize(t *testing.T, response *dns.Msg,
	minLength uint16, maxLength uint16,
) {
	t.Helper()
	packed, err := response.Pack()
	require.NoError(t, err)
	assert.Greater(t, len(packed), int(minLength))
	assert.LessOrEqual(t, len(packed), int(maxLength))
}

func Test_truncateToFit(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		makeResponse      func() *dns.Msg
		maxSize           uint16
		expectedDropped   bool
		expectedTruncated bool
		// expectedAnswerCount is only checked when
		// checkAnswerCount is set.
		expectedAnswerCount uint
		checkAnswerCount    bool
		expectedMaxPacked   uint16 // 0 to not check, for left oversized ones
		expectedPrefix      bool
	}{
		"fits_without_change": {
			makeResponse:        func() *dns.Msg { return newTestResponse(4) },
			maxSize:             1232,
			expectedDropped:     false,
			expectedTruncated:   false,
			expectedAnswerCount: 4,
			checkAnswerCount:    true,
			expectedMaxPacked:   1232,
		},
		"answers_dropped_to_fit": {
			makeResponse:      func() *dns.Msg { return newTestResponse(32) },
			maxSize:           dns.MinMsgSize,
			expectedDropped:   true,
			expectedTruncated: true,
			// The records kept must be the first ones of the
			// original answer section, in order, not an arbitrary
			// subset.
			expectedPrefix:    true,
			expectedMaxPacked: dns.MinMsgSize,
		},
		"no_answer_left_too_big_sets_tc": {
			makeResponse: func() *dns.Msg {
				const authorityCount uint = 40
				authority := make([]dns.RR, 0, authorityCount)
				for i := range authorityCount {
					authority = append(authority, &dns.NS{
						Hdr: dns.RR_Header{
							Name:   fmt.Sprintf("ns%02d.example.com.", i),
							Rrtype: dns.TypeNS,
							Class:  dns.ClassINET,
							Ttl:    300,
						},
						Ns: fmt.Sprintf("ns%02d.example.com.", i),
					})
				}
				response := newTestResponse(1)
				response.Answer = nil
				response.Ns = authority
				return response
			},
			maxSize:             dns.MinMsgSize,
			expectedDropped:     false,
			expectedTruncated:   true,
			expectedAnswerCount: 0,
			checkAnswerCount:    true,
			// Left oversized on purpose: with no answer record left
			// to drop, only the TC flag can be set, the client then
			// retries over TCP.
			expectedMaxPacked: 0,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			response := testCase.makeResponse()
			originalAnswers := make([]dns.RR, len(response.Answer))
			copy(originalAnswers, response.Answer)

			dropped := truncateToFit(response, testCase.maxSize)

			assert.Equal(t, testCase.expectedDropped, dropped)
			assert.Equal(t, testCase.expectedTruncated, response.Truncated)
			if testCase.checkAnswerCount {
				assert.Len(t, response.Answer, int(testCase.expectedAnswerCount))
			}
			if testCase.expectedPrefix {
				require.NotEmpty(t, response.Answer)
				require.Less(t, len(response.Answer), len(originalAnswers))
				assert.Equal(t, originalAnswers[:len(response.Answer)],
					response.Answer)
			}
			if testCase.expectedMaxPacked > 0 {
				requirePackedSize(t, response, 0, testCase.expectedMaxPacked)
			}
		})
	}
}

func Test_truncatingHandler_ServeDNS(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		network           string
		requestEDNS       uint16
		expectedTruncated bool
		expectedFull      bool // the 32 answers must all be kept
	}{
		"udp_without_edns_truncated_to_512": {
			network:           "udp",
			requestEDNS:       0,
			expectedTruncated: true,
		},
		"udp_advertising_512_truncated_to_512": {
			network:           "udp",
			requestEDNS:       512,
			expectedTruncated: true,
		},
		"udp_advertising_below_512_still_512": {
			network:           "udp",
			requestEDNS:       256,
			expectedTruncated: true,
		},
		"udp_advertising_1232_not_truncated": {
			network:           "udp",
			requestEDNS:       1232,
			expectedTruncated: false,
			expectedFull:      true,
		},
		"tcp_never_truncated": {
			network:           "tcp",
			requestEDNS:       512,
			expectedTruncated: false,
			expectedFull:      true,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			writer := NewMockResponseWriter(ctrl)
			if testCase.network == "tcp" {
				writer.EXPECT().RemoteAddr().Return(&net.TCPAddr{})
			} else {
				writer.EXPECT().RemoteAddr().Return(&net.UDPAddr{})
			}
			var written *dns.Msg
			writer.EXPECT().WriteMsg(gomock.AssignableToTypeOf(&dns.Msg{})).
				Do(func(message *dns.Msg) { written = message }).
				Return(nil)

			handler := New().Wrap(dns.HandlerFunc(
				func(w dns.ResponseWriter, _ *dns.Msg) {
					err := w.WriteMsg(newTestResponse(32))
					require.NoError(t, err)
				},
			))

			handler.ServeDNS(writer, newTestRequest(testCase.requestEDNS))

			require.NotNil(t, written)
			assert.Equal(t, testCase.expectedTruncated, written.Truncated)
			if testCase.expectedFull {
				assert.Len(t, written.Answer, 32)
				return
			}
			requirePackedSize(t, written, 0, dns.MinMsgSize)
			assert.Greater(t, len(written.Answer), 0,
				"truncation must keep as many answers as fit")
			assert.Less(t, len(written.Answer), 32)
		})
	}
}
