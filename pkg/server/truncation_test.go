package server

import (
	"fmt"
	"net"
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const truncationTestDomain = "us.aws.cdn.hf.co."

// newTruncationTestRequest returns a query for the test domain, with an
// OPT record advertising the given UDP payload size, or without one when
// the size is zero.
func newTruncationTestRequest(udpPayloadSize uint16) *dns.Msg {
	request := &dns.Msg{
		MsgHdr: dns.MsgHdr{Id: 1234, RecursionDesired: true},
		Question: []dns.Question{{
			Name:   truncationTestDomain,
			Qtype:  dns.TypeA,
			Qclass: dns.ClassINET,
		}},
	}
	if udpPayloadSize > 0 {
		request.SetEdns0(udpPayloadSize, false)
	}
	return request
}

// newTruncationTestResponse returns an answer for the test domain with
// the given number of A records. With 32 records the packed response
// exceeds 512 bytes while fitting within 1232 bytes, the UDP payload
// size this server advertises.
func newTruncationTestResponse(answerCount int) *dns.Msg {
	answers := make([]dns.RR, 0, answerCount)
	for i := range answerCount {
		answers = append(answers, &dns.A{
			Hdr: dns.RR_Header{
				Name:   truncationTestDomain,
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
		Question: newTruncationTestRequest(0).Question,
		Answer:   answers,
	}
}

func requirePackedSize(t *testing.T, response *dns.Msg,
	minLength int, maxLength int,
) {
	t.Helper()
	packed, err := response.Pack()
	require.NoError(t, err)
	assert.Greater(t, len(packed), minLength)
	assert.LessOrEqual(t, len(packed), maxLength)
}

func Test_truncateToFit(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		makeResponse      func() *dns.Msg
		maxSize           int
		expectedDropped   bool
		expectedTruncated bool
		expectedAnswers   int // -1 to not check the count
		expectedMaxPacked int // 0 to not check, for responses left oversized
	}{
		"fits_without_change": {
			makeResponse:      func() *dns.Msg { return newTruncationTestResponse(4) },
			maxSize:           1232,
			expectedDropped:   false,
			expectedTruncated: false,
			expectedAnswers:   4,
			expectedMaxPacked: 1232,
		},
		"answers_dropped_to_fit": {
			makeResponse:      func() *dns.Msg { return newTruncationTestResponse(32) },
			maxSize:           dns.MinMsgSize,
			expectedDropped:   true,
			expectedTruncated: true,
			expectedAnswers:   -1,
			expectedMaxPacked: dns.MinMsgSize,
		},
		"no_answer_left_too_big_sets_tc": {
			makeResponse: func() *dns.Msg {
				authority := make([]dns.RR, 0, 40)
				for i := range 40 {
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
				response := newTruncationTestResponse(1)
				response.Answer = nil
				response.Ns = authority
				return response
			},
			maxSize:           dns.MinMsgSize,
			expectedDropped:   false,
			expectedTruncated: true,
			expectedAnswers:   0,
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

			dropped := truncateToFit(response, testCase.maxSize)

			assert.Equal(t, testCase.expectedDropped, dropped)
			assert.Equal(t, testCase.expectedTruncated, response.Truncated)
			if testCase.expectedAnswers >= 0 {
				assert.Len(t, response.Answer, testCase.expectedAnswers)
			}
			if testCase.expectedMaxPacked > 0 {
				requirePackedSize(t, response, -1, testCase.expectedMaxPacked)
			}
		})
	}
}

func Test_truncateToFit_keeps_prefix_of_answers(t *testing.T) {
	t.Parallel()

	response := newTruncationTestResponse(32)
	requirePackedSize(t, response, dns.MinMsgSize, 1232)
	originalAnswers := make([]dns.RR, len(response.Answer))
	copy(originalAnswers, response.Answer)

	dropped := truncateToFit(response, dns.MinMsgSize)
	require.True(t, dropped)
	require.NotEmpty(t, response.Answer)
	require.Less(t, len(response.Answer), len(originalAnswers))

	// The records kept must be the first ones of the original answer
	// section, in order, not an arbitrary subset.
	assert.Equal(t, originalAnswers[:len(response.Answer)], response.Answer)
}

type recordingWriter struct {
	dns.ResponseWriter
	network         string
	messagesWritten []*dns.Msg
}

func (w *recordingWriter) RemoteAddr() net.Addr {
	if w.network == "tcp" {
		return &net.TCPAddr{}
	}
	return &net.UDPAddr{}
}

func (w *recordingWriter) WriteMsg(message *dns.Msg) error {
	w.messagesWritten = append(w.messagesWritten, message)
	return nil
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

			writer := &recordingWriter{network: testCase.network}
			handler := &truncatingHandler{
				next: dns.HandlerFunc(func(w dns.ResponseWriter, _ *dns.Msg) {
					err := w.WriteMsg(newTruncationTestResponse(32))
					require.NoError(t, err)
				}),
			}

			handler.ServeDNS(writer, newTruncationTestRequest(testCase.requestEDNS))

			require.Len(t, writer.messagesWritten, 1)
			written := writer.messagesWritten[0]
			assert.Equal(t, testCase.expectedTruncated, written.Truncated)
			if testCase.expectedFull {
				assert.Len(t, written.Answer, 32)
				return
			}
			requirePackedSize(t, written, -1, dns.MinMsgSize)
			assert.Greater(t, len(written.Answer), 0,
				"truncation must keep as many answers as fit")
			assert.Less(t, len(written.Answer), 32)
		})
	}
}
