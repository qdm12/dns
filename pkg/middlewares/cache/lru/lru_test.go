package lru

import (
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func newTestMsgs(name string, expUnix uint32) (request, response *dns.Msg) {
	request = &dns.Msg{Question: []dns.Question{{Name: name}}}
	response = &dns.Msg{Answer: []dns.RR{&dns.TXT{
		Txt: []string{name},
		Hdr: dns.RR_Header{
			Rrtype: dns.TypeTXT,
			Ttl:    expUnix,
		},
	}}}
	response = response.Copy() // transform nil slices -> empty slices
	return request, response
}

func Test_LRU_Add_Get(t *testing.T) {
	t.Parallel()

	newSOA := func(ttl, minimum uint32) *dns.SOA {
		return &dns.SOA{
			Hdr: dns.RR_Header{
				Name:   "example.com.",
				Rrtype: dns.TypeSOA,
				Class:  dns.ClassINET,
				Ttl:    ttl,
			},
			Ns:      "ns1.example.com.",
			Mbox:    "admin.example.com.",
			Serial:  1,
			Refresh: 2,
			Retry:   3,
			Expire:  4,
			Minttl:  minimum,
		}
	}
	newTXTAnswer := func(ttl uint32) dns.RR {
		return &dns.TXT{
			Hdr: dns.RR_Header{
				Name:   "example.com.",
				Rrtype: dns.TypeTXT,
				Class:  dns.ClassINET,
				Ttl:    ttl,
			},
			Txt: []string{"text"},
		}
	}

	testCases := map[string]struct {
		rcode     int
		answers   []dns.RR
		authority []dns.RR
		// getOffset is the delay between insertion and retrieval.
		getOffset time.Duration
		// expectInsert tells an entry rejected by Add apart from an
		// entry expiring before it can be retrieved.
		expectInsert bool
		expectHit    bool
	}{
		"nxdomain_with_soa_cached_and_replayed": {
			rcode:        dns.RcodeNameError,
			authority:    []dns.RR{newSOA(60, 30)},
			expectInsert: true,
			expectHit:    true,
		},
		"nodata_with_soa_cached_and_replayed": {
			rcode:        dns.RcodeSuccess,
			authority:    []dns.RR{newSOA(60, 30)},
			expectInsert: true,
			expectHit:    true,
		},
		"nxdomain_soa_minimum_below_ttl_expires_at_minimum": {
			rcode:        dns.RcodeNameError,
			authority:    []dns.RR{newSOA(100, 10)},
			getOffset:    15 * time.Second,
			expectInsert: true,
		},
		"nxdomain_soa_ttl_below_minimum_expires_at_ttl": {
			rcode:        dns.RcodeNameError,
			authority:    []dns.RR{newSOA(10, 100)},
			getOffset:    15 * time.Second,
			expectInsert: true,
		},
		"nxdomain_retrieved_within_negative_ttl_hits": {
			rcode:        dns.RcodeNameError,
			authority:    []dns.RR{newSOA(100, 100)},
			getOffset:    15 * time.Second,
			expectInsert: true,
			expectHit:    true,
		},
		"nxdomain_zero_soa_clamped_to_floor_hits_at_insertion": {
			rcode:        dns.RcodeNameError,
			authority:    []dns.RR{newSOA(0, 0)},
			expectInsert: true,
			expectHit:    true,
		},
		"nxdomain_zero_soa_floor_expires_after_one_second": {
			rcode:        dns.RcodeNameError,
			authority:    []dns.RR{newSOA(0, 0)},
			getOffset:    time.Second,
			expectInsert: true,
		},
		"nxdomain_without_soa_not_cached": {
			rcode: dns.RcodeNameError,
		},
		"nodata_without_soa_not_cached": {
			rcode: dns.RcodeSuccess,
		},
		"servfail_with_soa_not_cached": {
			rcode:     dns.RcodeServerFailure,
			authority: []dns.RR{newSOA(60, 30)},
		},
		"refused_without_soa_not_cached": {
			rcode: dns.RcodeRefused,
		},
		"positive_answer_retrieved_within_ttl_hits": {
			rcode:        dns.RcodeSuccess,
			answers:      []dns.RR{newTXTAnswer(60)},
			getOffset:    30 * time.Second,
			expectInsert: true,
			expectHit:    true,
		},
		"positive_answer_expires_at_answer_ttl": {
			rcode:        dns.RcodeSuccess,
			answers:      []dns.RR{newTXTAnswer(60)},
			getOffset:    61 * time.Second,
			expectInsert: true,
		},
		"positive_empty_answer_records_not_cached": {
			rcode: dns.RcodeSuccess,
			answers: []dns.RR{&dns.A{
				Hdr: dns.RR_Header{
					Name:   "example.com.",
					Rrtype: dns.TypeA,
					Class:  dns.ClassINET,
					Ttl:    60,
				},
			}},
		},
	}

	for testCaseName, testCase := range testCases {
		t.Run(testCaseName, func(t *testing.T) {
			t.Parallel()

			const (
				maxEntries = 10
				baseUnix   = int64(1_700_000_000)
				recordName = "example.com."
				responseID = uint16(5678)
			)

			ctrl := gomock.NewController(t)

			metrics := NewMockMetrics(ctrl)
			metrics.EXPECT().SetCacheType(CacheType)
			metrics.EXPECT().CacheMaxEntriesSet(maxEntries)

			cache, err := New(Settings{MaxEntries: maxEntries, Metrics: metrics})
			require.NoError(t, err)

			now := time.Unix(baseUnix, 0)
			cache.timeNow = func() time.Time { return now }

			request := &dns.Msg{Question: []dns.Question{{
				Name:   recordName,
				Qtype:  dns.TypeTXT,
				Qclass: dns.ClassINET,
			}}}
			response := &dns.Msg{
				MsgHdr:   dns.MsgHdr{Id: responseID, Response: true, Rcode: testCase.rcode},
				Question: request.Question,
				Answer:   testCase.answers,
				Ns:       testCase.authority,
			}
			response = response.Copy() // transform nil slices -> empty slices

			if testCase.expectInsert {
				metrics.EXPECT().CacheInsertInc()
			} else {
				metrics.EXPECT().CacheInsertEmptyInc()
			}
			cache.Add(request, response)

			now = now.Add(testCase.getOffset)

			switch {
			case testCase.expectHit:
				metrics.EXPECT().CacheHitInc()
				retrievedResponse := cache.Get(request)
				assert.Equal(t, response, retrievedResponse)
			case testCase.expectInsert:
				// The entry was stored but expired before retrieval:
				// Get counts the hit before checking the expiration.
				metrics.EXPECT().CacheHitInc()
				metrics.EXPECT().CacheRemoveInc()
				metrics.EXPECT().CacheExpiredInc()
				retrievedResponse := cache.Get(request)
				assert.Nil(t, retrievedResponse)
			default:
				metrics.EXPECT().CacheMissInc()
				retrievedResponse := cache.Get(request)
				assert.Nil(t, retrievedResponse)
			}
		})
	}
}

func Test_lru_e2e(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	nowUnix := uint32(time.Now().Unix()) //nolint:gosec
	expUnix := nowUnix + 1000

	const maxEntries = 2
	metrics := NewMockMetrics(ctrl)
	settings := Settings{
		MaxEntries: maxEntries,
		Metrics:    metrics,
	}

	requestA, responseA := newTestMsgs("A", expUnix)
	requestB, responseB := newTestMsgs("B", expUnix)
	requestC, responseC := newTestMsgs("C", expUnix)

	metrics.EXPECT().SetCacheType(CacheType)
	metrics.EXPECT().CacheMaxEntriesSet(settings.MaxEntries)
	lru, err := New(settings)
	require.NoError(t, err)

	metrics.EXPECT().CacheInsertInc()
	lru.Add(requestA, responseA)

	metrics.EXPECT().CacheInsertInc()
	lru.Add(requestB, responseB)

	metrics.EXPECT().CacheMoveInc()
	lru.Add(requestA, responseA)

	metrics.EXPECT().CacheRemoveInc()
	metrics.EXPECT().CacheInsertInc()
	lru.Add(requestC, responseC)

	metrics.EXPECT().CacheHitInc()
	response := lru.Get(requestA)
	assert.Equal(t, responseA, response)

	metrics.EXPECT().CacheMissInc()
	response = lru.Get(requestB)
	assert.Nil(t, response)

	metrics.EXPECT().CacheHitInc()
	response = lru.Get(requestC)
	assert.Equal(t, responseC, response)
}
