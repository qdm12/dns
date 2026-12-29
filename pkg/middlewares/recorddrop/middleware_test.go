package recorddrop

import (
	"net"
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func Test_New(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		makeSettings func(ctrl *gomock.Controller) Settings
		expectedErr  error
	}{
		"invalid_settings": {
			makeSettings: func(_ *gomock.Controller) Settings {
				return Settings{DropRecordTypes: []uint16{dns.TypeAAAA}}
			},
			expectedErr: ErrLoggerMustBeSet,
		},
		"no_drop_record_types": {
			makeSettings: func(_ *gomock.Controller) Settings {
				return Settings{}
			},
		},
		"valid": {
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

			middleware, err := New(settings)

			assert.ErrorIs(t, err, testCase.expectedErr)
			if err == nil {
				assert.Equal(t, "record drop", middleware.String())
			}
		})
	}
}

func Test_Middleware_Wrap(t *testing.T) {
	t.Parallel()

	middleware, err := New(Settings{})
	require.NoError(t, err)

	upstream := &namedHandler{name: "upstream"}

	wrapped := middleware.Wrap(upstream)

	// The middleware is a no-op when no record type is dropped, so the
	// upstream handler is returned untouched.
	assert.Same(t, upstream, wrapped)
}

func Test_handler_ServeDNS(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		// makeRequest returns the request to serve.
		makeRequest func() *dns.Msg
		// makeUpstreamResponse returns the response the wrapped handler
		// writes, or nil when the wrapped handler must not be called.
		makeUpstreamResponse func(request *dns.Msg) *dns.Msg
		// makeLogger returns a logger configured to expect the log calls
		// of the expected outcome.
		makeLogger func(ctrl *gomock.Controller) Logger
		// makeMetrics returns metrics configured to expect the metric calls
		// of the expected outcome.
		makeMetrics func(ctrl *gomock.Controller) Metrics
		// makeExpectedResponse returns the response expected to be written.
		makeExpectedResponse func(request *dns.Msg) *dns.Msg
	}{
		"aaaa_query_answered_nodata": {
			makeRequest: func() *dns.Msg { return newRequest(dns.TypeAAAA) },
			makeLogger: func(ctrl *gomock.Controller) Logger {
				logger := NewMockLogger(ctrl)
				logger.EXPECT().Log(
					"dropped AAAA query of example.com. and answered with NODATA")
				return logger
			},
			makeMetrics: func(ctrl *gomock.Controller) Metrics {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().RecordsDroppedInc("AAAA")
				return metrics
			},
			makeExpectedResponse: func(request *dns.Msg) *dns.Msg {
				return new(dns.Msg).SetRcode(request, dns.RcodeSuccess)
			},
		},
		"aaaa_records_dropped_from_response": {
			makeRequest: func() *dns.Msg { return newRequest(dns.TypeA) },
			makeUpstreamResponse: func(request *dns.Msg) *dns.Msg {
				return newResponse(request, newARecord(), newAAAARecord())
			},
			makeLogger: func(ctrl *gomock.Controller) Logger {
				logger := NewMockLogger(ctrl)
				logger.EXPECT().Log("dropped AAAA record of example.com. from response")
				return logger
			},
			makeMetrics: func(ctrl *gomock.Controller) Metrics {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().RecordsDroppedInc("AAAA")
				return metrics
			},
			makeExpectedResponse: func(request *dns.Msg) *dns.Msg {
				return newResponse(request, newARecord())
			},
		},
		"any_query_keeps_other_records": {
			// The ANY question type is not dropped, so the query reaches
			// upstream, but the AAAA records of the response are dropped.
			makeRequest: func() *dns.Msg { return newRequest(dns.TypeANY) },
			makeUpstreamResponse: func(request *dns.Msg) *dns.Msg {
				return newResponse(request, newARecord(), newAAAARecord())
			},
			makeLogger: func(ctrl *gomock.Controller) Logger {
				logger := NewMockLogger(ctrl)
				logger.EXPECT().Log("dropped AAAA record of example.com. from response")
				return logger
			},
			makeMetrics: func(ctrl *gomock.Controller) Metrics {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().RecordsDroppedInc("AAAA")
				return metrics
			},
			makeExpectedResponse: func(request *dns.Msg) *dns.Msg {
				return newResponse(request, newARecord())
			},
		},
		"all_answers_dropped": {
			makeRequest: func() *dns.Msg { return newRequest(dns.TypeANY) },
			makeUpstreamResponse: func(request *dns.Msg) *dns.Msg {
				return newResponse(request, newAAAARecord())
			},
			makeLogger: func(ctrl *gomock.Controller) Logger {
				logger := NewMockLogger(ctrl)
				logger.EXPECT().Log("dropped AAAA record of example.com. from response")
				return logger
			},
			makeMetrics: func(ctrl *gomock.Controller) Metrics {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().RecordsDroppedInc("AAAA")
				return metrics
			},
			makeExpectedResponse: func(request *dns.Msg) *dns.Msg {
				// The middleware leaves the answers section empty.
				response := new(dns.Msg).SetReply(request)
				response.Answer = []dns.RR{}
				return response
			},
		},
		"nothing_dropped": {
			makeRequest: func() *dns.Msg { return newRequest(dns.TypeA) },
			makeUpstreamResponse: func(request *dns.Msg) *dns.Msg {
				return newResponse(request, newARecord())
			},
			makeLogger: func(ctrl *gomock.Controller) Logger {
				return NewMockLogger(ctrl)
			},
			makeMetrics: func(ctrl *gomock.Controller) Metrics {
				return NewMockMetrics(ctrl)
			},
			makeExpectedResponse: func(request *dns.Msg) *dns.Msg {
				return newResponse(request, newARecord())
			},
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			request := testCase.makeRequest()
			var upstreamResponse *dns.Msg
			if testCase.makeUpstreamResponse != nil {
				upstreamResponse = testCase.makeUpstreamResponse(request)
			}

			writer := NewMockResponseWriter(ctrl)
			writer.EXPECT().WriteMsg(testCase.makeExpectedResponse(request))

			upstream := dns.HandlerFunc(func(w dns.ResponseWriter, _ *dns.Msg) {
				if upstreamResponse == nil {
					t.Errorf("upstream handler must not have been called")
					return
				}
				_ = w.WriteMsg(upstreamResponse)
			})

			middleware, err := New(Settings{
				DropRecordTypes: []uint16{dns.TypeAAAA},
				Logger:          testCase.makeLogger(ctrl),
				Metrics:         testCase.makeMetrics(ctrl),
			})
			require.NoError(t, err)

			middleware.Wrap(upstream).ServeDNS(writer, request)
		})
	}
}

type namedHandler struct{ name string }

func (h *namedHandler) ServeDNS(_ dns.ResponseWriter, _ *dns.Msg) {}

func (h *namedHandler) String() string { return h.name }

func newRequest(qtype uint16) *dns.Msg {
	return &dns.Msg{
		MsgHdr: dns.MsgHdr{Id: 4520},
		Question: []dns.Question{{
			Name:   "example.com.",
			Qtype:  qtype,
			Qclass: dns.ClassINET,
		}},
	}
}

// newResponse returns a reply to the request carrying the given answers.
func newResponse(request *dns.Msg, answers ...dns.RR) *dns.Msg {
	response := new(dns.Msg).SetReply(request)
	response.Answer = answers

	return response
}

func newARecord() *dns.A {
	return &dns.A{
		Hdr: dns.RR_Header{
			Name:   "example.com.",
			Rrtype: dns.TypeA,
			Class:  dns.ClassINET,
			Ttl:    30,
		},
		A: net.ParseIP("1.1.1.1"),
	}
}

func newAAAARecord() *dns.AAAA {
	return &dns.AAAA{
		Hdr: dns.RR_Header{
			Name:   "example.com.",
			Rrtype: dns.TypeAAAA,
			Class:  dns.ClassINET,
			Ttl:    30,
		},
		AAAA: net.ParseIP("::1"),
	}
}
