package pool

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func Test_Pool_Get(t *testing.T) { //nolint:maintidx
	t.Parallel()

	now := time.Unix(10000, 0)
	timeNow := func() time.Time {
		return now
	}

	dialer, runErr := startLocalTCPServer(t, handleConnCopy)

	testCases := map[string]struct {
		makePool     func(ctrl *gomock.Controller) *Pool
		conn         net.Conn
		errMessage   string
		expectedPool *Pool
	}{
		"error_on_first_connection_of_address": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				// [Pool.newConn] metric calls
				metrics.EXPECT().NewConnsInc("127.0.0.1:0", outcomeError)
				// [Pool.Get] metric calls
				metrics.EXPECT().GetConnInc("127.0.0.1:0", outcomeError)
				return &Pool{
					dialer:  dialer,
					metrics: metrics,
					timeNow: timeNow,
					addrConns: []addressConns{
						{address: "127.0.0.1:0", conns: []poolConn{}},
					},
				}
			},
			errMessage: "creating connection: dial tcp 127.0.0.1:0: connect: connection refused",
			// A dead slot is left behind, so the next call renews it instead of
			// dialing the same address again, see [Pool.reserveDeadSlot].
			expectedPool: &Pool{
				dialer:         dialer,
				oneConnPerAddr: true,
				addrConns: []addressConns{
					{address: "127.0.0.1:0", conns: []poolConn{{
						addrIndex: 0,
						connIndex: 0,
						created:   now,
						lastUsed:  now,
						dead:      true,
					}}},
				},
			},
		},
		"error_on_first_connection_of_one_of_two_addresses": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				// [Pool.newConn] metric calls
				metrics.EXPECT().NewConnsInc("127.0.0.1:0", outcomeError)
				// [Pool.Get] metric calls
				metrics.EXPECT().GetConnInc("127.0.0.1:0", outcomeError)
				return &Pool{
					dialer:  dialer,
					metrics: metrics,
					timeNow: timeNow,
					addrConns: []addressConns{
						{address: dialer.Addresses()[0], conns: []poolConn{{}}},
						{address: "127.0.0.1:0", conns: []poolConn{}}, // start here
					},
					lastUsedAddrIndex: 0,
				}
			},
			errMessage: "creating connection: dial tcp 127.0.0.1:0: connect: connection refused",
			// The dead address keeps the other one usable: it has a dead slot to
			// renew when its turn comes, instead of being dialed on every call.
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 1,
				oneConnPerAddr:    true,
				addrConns: []addressConns{
					{address: dialer.Addresses()[0], conns: []poolConn{{}}},
					{address: "127.0.0.1:0", conns: []poolConn{{
						addrIndex: 1,
						connIndex: 0,
						created:   now,
						lastUsed:  now,
						dead:      true,
					}}},
				},
			},
		},
		"new_connection_for_address_without_connection": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				// [Pool.newConn] metric calls
				metrics.EXPECT().NewConnsInc(dialer.Addresses()[0], outcomeSuccess)
				metrics.EXPECT().LiveConnInc(dialer.Addresses()[0])
				// [Pool.Get] metric calls
				metrics.EXPECT().GetConnInc(dialer.Addresses()[0], outcomeSuccess)
				return &Pool{
					dialer:  dialer,
					metrics: metrics,
					timeNow: timeNow,
					addrConns: []addressConns{
						{address: "already_has_a_conn", conns: []poolConn{{}}},
						{address: "already_has_a_conn", conns: []poolConn{{}}}, // start here
						{address: dialer.Addresses()[0], conns: []poolConn{}},
					},
				}
			},
			conn: poolConn{
				addrIndex: 2,
				connIndex: 0,
				inUse:     true,
				created:   now,
				lastUsed:  now,
			},
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 2,
				oneConnPerAddr:    true,
				addrConns: []addressConns{
					{address: "already_has_a_conn", conns: []poolConn{{}}},
					{address: "already_has_a_conn", conns: []poolConn{{}}},
					{address: dialer.Addresses()[0], conns: []poolConn{{
						addrIndex: 2,
						connIndex: 0,
						inUse:     true,
						created:   now,
						lastUsed:  now,
					}}},
				},
			},
		},
		"all_connections_are_in_use": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				// [Pool.newConn] metric calls
				metrics.EXPECT().NewConnsInc(dialer.Addresses()[0], outcomeSuccess)
				metrics.EXPECT().LiveConnInc(dialer.Addresses()[0])
				// [Pool.Get] metric calls
				metrics.EXPECT().GetConnInc(dialer.Addresses()[0], outcomeSuccess)
				return &Pool{
					dialer:         dialer,
					metrics:        metrics,
					timeNow:        timeNow,
					oneConnPerAddr: true,
					addrConns: []addressConns{
						{address: "previously_used_address", conns: []poolConn{{inUse: true}}},
						{address: "two_connections_in_use", conns: []poolConn{{inUse: true}, {inUse: true}}}, // start here
						// Pick this one because it's the closest with minimum connections
						{address: dialer.Addresses()[0], conns: []poolConn{{inUse: true}}},
						{address: "too_far_from_next", conns: []poolConn{{inUse: true}}},
					},
				}
			},
			conn: poolConn{
				addrIndex: 2,
				connIndex: 1,
				inUse:     true,
				created:   now,
				lastUsed:  now,
			},
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 2,
				oneConnPerAddr:    true,
				addrConns: []addressConns{
					{address: "previously_used_address", conns: []poolConn{{inUse: true}}},
					{address: "two_connections_in_use", conns: []poolConn{{inUse: true}, {inUse: true}}},
					{address: dialer.Addresses()[0], conns: []poolConn{{inUse: true}, {
						addrIndex: 2,
						connIndex: 1,
						inUse:     true,
						created:   now,
						lastUsed:  now,
					}}},
					{address: "too_far_from_next", conns: []poolConn{{inUse: true}}},
				},
			},
		},
		"error_on_new_and_all_connections_are_in_use": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				// [Pool.newConn] metric calls
				metrics.EXPECT().NewConnsInc("127.0.0.1:0", outcomeError)
				// [Pool.Get] metric calls
				metrics.EXPECT().GetConnInc("127.0.0.1:0", outcomeError)
				return &Pool{
					dialer:         dialer,
					metrics:        metrics,
					oneConnPerAddr: true,
					addrConns: []addressConns{
						{address: "previously_used_address", conns: []poolConn{{inUse: true}}},
						{address: "127.0.0.1:0", conns: []poolConn{{inUse: true}}},
					},
				}
			},
			errMessage: "creating connection: dial tcp 127.0.0.1:0: connect: connection refused",
			expectedPool: &Pool{
				dialer:         dialer,
				oneConnPerAddr: true,
				addrConns: []addressConns{
					{address: "previously_used_address", conns: []poolConn{{inUse: true}}},
					{address: "127.0.0.1:0", conns: []poolConn{{inUse: true}}},
				},
			},
		},
		"found_live_connection": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().GetConnInc(dialer.Addresses()[0], outcomeSuccess)

				liveNetConn, err := dialer.Dial(context.Background(), "tcp", dialer.Addresses()[0])
				require.NoError(t, err)
				liveConn := poolConn{
					Conn:      liveNetConn,
					addrIndex: 1,
					connIndex: 0,
					inUse:     false,
					created:   now,
					lastUsed:  now,
				}

				return &Pool{
					dialer:         dialer,
					metrics:        metrics,
					oneConnPerAddr: true,
					timeNow:        timeNow,
					addrConns: []addressConns{
						{address: "previously_used", conns: []poolConn{{}}},
						{address: dialer.Addresses()[0], conns: []poolConn{liveConn}}, // start here
					},
				}
			},
			conn: poolConn{
				addrIndex: 1,
				connIndex: 0,
				inUse:     true,
				created:   now,
				lastUsed:  now,
			},
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 1,
				oneConnPerAddr:    true,
				addrConns: []addressConns{
					{address: "previously_used", conns: []poolConn{{}}},
					{address: dialer.Addresses()[0], conns: []poolConn{{
						addrIndex: 1,
						connIndex: 0,
						inUse:     true,
						created:   now,
						lastUsed:  now,
					}}},
				},
			},
		},
		"found_dead_connection_renew_error": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				// [Pool.renew] metric calls
				metrics.EXPECT().NewConnsInc("127.0.0.1:0", outcomeError)
				metrics.EXPECT().RenewConnInc("127.0.0.1:0", renewReasonMarkedDead, outcomeError)
				// [Pool.Get] metric calls
				metrics.EXPECT().GetConnInc("127.0.0.1:0", outcomeError)

				return &Pool{
					dialer:         dialer,
					metrics:        metrics,
					timeNow:        timeNow,
					oneConnPerAddr: true,
					addrConns: []addressConns{
						{address: "previously_used", conns: []poolConn{{}}},
						{address: "127.0.0.1:0", conns: []poolConn{{
							Conn:      &noopConn{},
							addrIndex: 1,
							connIndex: 0,
							dead:      true,
							created:   now.Add(-time.Second),
						}}}, // start here
					},
				}
			},
			errMessage: "renewing dead connection: dial tcp 127.0.0.1:0: connect: connection refused",
			expectedPool: &Pool{
				dialer:            dialer,
				oneConnPerAddr:    true,
				lastUsedAddrIndex: 1,
				addrConns: []addressConns{
					{address: "previously_used", conns: []poolConn{{}}},
					{address: "127.0.0.1:0", conns: []poolConn{{
						Conn:      &noopConn{},
						addrIndex: 1,
						connIndex: 0,
						dead:      true,
						created:   now.Add(-time.Second),
					}}},
				},
			},
		},
		"found_dead_connection_renew_success": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				address := dialer.Addresses()[0]
				// [Pool.renew] metric calls
				metrics.EXPECT().NewConnsInc(address, outcomeSuccess)
				metrics.EXPECT().RenewConnInc(address, renewReasonMarkedDead, outcomeSuccess)
				// [Pool.Get] metric calls
				metrics.EXPECT().LiveConnInc(address)
				metrics.EXPECT().GetConnInc(address, outcomeSuccess)

				return &Pool{
					dialer:         dialer,
					metrics:        metrics,
					oneConnPerAddr: true,
					timeNow:        timeNow,
					addrConns: []addressConns{
						{address: "previously_used", conns: []poolConn{{}}},
						{address: dialer.Addresses()[0], conns: []poolConn{{
							Conn:      &noopConn{},
							addrIndex: 1,
							connIndex: 0,
							dead:      true,
							created:   now.Add(-time.Second),
							lastUsed:  now,
						}}}, // start here
					},
				}
			},
			conn: poolConn{
				addrIndex: 1,
				connIndex: 0,
				inUse:     true,
				created:   now,
				lastUsed:  now,
			},
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 1,
				oneConnPerAddr:    true,
				addrConns: []addressConns{
					{address: "previously_used", conns: []poolConn{{}}},
					{address: dialer.Addresses()[0], conns: []poolConn{{
						addrIndex: 1,
						connIndex: 0,
						inUse:     true,
						created:   now,
						lastUsed:  now,
					}}},
				},
			},
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)

			pool := testCase.makePool(ctrl)

			ctx := context.Background()
			const network = "tcp"
			conn, err := pool.Get(ctx, network)

			if testCase.errMessage != "" {
				assert.EqualError(t, err, testCase.errMessage)
			} else {
				require.NoError(t, err)
				checkConnCopies(t, conn)
				poolConn := conn.(poolConn) //nolint:forcetypeassert
				poolConn.Conn = nil         // ignore net.Conn comparison
				poolConn.id = 0
				conn = poolConn
				pool.addrConns[poolConn.addrIndex].conns[poolConn.connIndex].Conn = nil
			}
			assert.Equal(t, testCase.conn, conn)
			clearPoolFieldsForComparison(pool)
			assert.Equal(t, testCase.expectedPool, pool)
		})
	}
	select {
	case err := <-runErr:
		require.NoError(t, err)
	default:
	}

	// Checks that an address which cannot be reached before it had its first
	// connection only costs its share of the calls, and does not block the other
	// addresses, see https://github.com/qdm12/dns/issues/156.
	t.Run("unreachable_address_does_not_block_other_addresses", func(t *testing.T) {
		t.Parallel()

		errUnreachable := errors.New("dial tcp 192.0.2.1:853: connect: connection refused")
		ctx := t.Context()

		ctrl := gomock.NewController(t)
		dialer := NewMockDialer(ctrl)
		metrics := NewMockMetrics(ctrl)

		dialer.EXPECT().Addresses().Return([]string{"1.1.1.1:853", "192.0.2.1:853"})
		// Expectations are matched in declaration order: the dead address is dialed
		// for its first connection and fails, the live address is dialed, then the
		// dead slot left behind is renewed twice and fails, until the last dial
		// succeeds, which is when the dead address becomes reachable again.
		dialer.EXPECT().Dial(ctx, "tcp", "192.0.2.1:853").Return(nil, errUnreachable)
		dialer.EXPECT().Dial(ctx, "tcp", "1.1.1.1:853").Return(&noopConn{}, nil)
		dialer.EXPECT().Dial(ctx, "tcp", "192.0.2.1:853").Return(nil, errUnreachable).Times(2)
		dialer.EXPECT().Dial(ctx, "tcp", "192.0.2.1:853").Return(&noopConn{}, nil)

		// [Pool.newConn] and [Pool.renew] metric calls, both of which report
		// [Metrics.NewConnsInc]: the dead address fails once when dialed for its first
		// connection, and twice when its dead slot is renewed.
		metrics.EXPECT().NewConnsInc("1.1.1.1:853", outcomeSuccess)
		metrics.EXPECT().NewConnsInc("192.0.2.1:853", outcomeError).Times(3)
		metrics.EXPECT().NewConnsInc("192.0.2.1:853", outcomeSuccess)
		metrics.EXPECT().RenewConnInc("192.0.2.1:853", renewReasonMarkedDead, outcomeError).Times(2)
		metrics.EXPECT().RenewConnInc("192.0.2.1:853", renewReasonMarkedDead, outcomeSuccess)
		metrics.EXPECT().LiveConnInc("1.1.1.1:853")
		metrics.EXPECT().LiveConnInc("192.0.2.1:853")
		// [Pool.Get] metric calls, one per call.
		metrics.EXPECT().GetConnInc("1.1.1.1:853", outcomeSuccess).Times(4)
		metrics.EXPECT().GetConnInc("192.0.2.1:853", outcomeSuccess)
		metrics.EXPECT().GetConnInc("192.0.2.1:853", outcomeError).Times(3)
		// [Pool.Put] metric calls, one per connection obtained.
		metrics.EXPECT().PutConnInc("1.1.1.1:853", connStateLive).Times(4)
		metrics.EXPECT().PutConnInc("192.0.2.1:853", connStateLive)
		metrics.EXPECT().RecordUseTime("1.1.1.1:853", time.Duration(0)).Times(4)
		metrics.EXPECT().RecordUseTime("192.0.2.1:853", time.Duration(0))

		pool := New(dialer, metrics)
		// Use the frozen time of the parent test so the in-use durations recorded by
		// [Pool.Put] are zero.
		pool.timeNow = timeNow

		getConn := func() (ok bool) {
			conn, err := pool.Get(ctx, "tcp")
			if err != nil {
				return false
			}
			pool.Put(conn)
			return true
		}

		// The dead address has no connection yet, so it costs one call in two: the
		// call which dials it, and the call which renews the dead slot left behind.
		successes := make([]bool, 0, 6)
		for range 6 {
			successes = append(successes, getConn())
		}
		assert.Equal(t, []bool{false, true, false, true, false, true}, successes)

		// Once the address is reachable again, its dead slot is renewed and both
		// addresses answer, so the two next calls cannot both fail.
		assert.True(t, getConn(), "expected a connection once the address is reachable")
		assert.True(t, getConn(), "expected a connection once the address is reachable")
	})
}

func Test_Pool_findNextAvailConn(t *testing.T) {
	t.Parallel()

	now := time.Unix(10000, 0)

	testCases := map[string]struct {
		addrConns         []addressConns
		lastUsedAddrIndex int
		conn              poolConn
		found             bool
		live              bool
	}{
		"single_address_no_conn": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{}},
			},
			found: false,
		},
		"single_address_single_conn": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{lastUsed: now}}},
			},
			conn:  poolConn{lastUsed: now},
			found: true,
			live:  true,
		},
		"single_address_single_conn_in_use": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{inUse: true}}},
			},
			found: false,
		},
		"single_address_single_conn_dead": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{dead: true}}},
			},
			conn:  poolConn{dead: true},
			found: true,
			live:  false,
		},
		"single_address_multiple_conns_get_live": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{
					{inUse: true},
					{dead: true},
					{lastUsed: now}, // live available
					{dead: true},
				}},
			},
			conn:  poolConn{lastUsed: now},
			found: true,
			live:  true,
		},
		"single_address_multiple_conns_get_dead": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{
					{inUse: true},
					{dead: true, lastUsed: now}, // use the first dead found if no live available
					{dead: true},
				}},
			},
			conn:  poolConn{dead: true, lastUsed: now},
			found: true,
			live:  false,
		},
		"multiple_addresses_use_from_last_used": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{lastUsed: now}}}, // previously used, but only available
				{address: "B", conns: []poolConn{{inUse: true}}},   // checked first, all in use.
				{address: "C", conns: []poolConn{{inUse: true}}},   // checked second, all in use.
			},
			lastUsedAddrIndex: 0,
			conn:              poolConn{lastUsed: now},
			found:             true,
			live:              true,
		},
		"multiple_addresses_use_next_live": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{lastUsed: now.Add(-time.Second)}}}, // previously used
				{address: "B", conns: []poolConn{{inUse: true}}},                     // checked first, all in use.
				{address: "C", conns: []poolConn{{lastUsed: now}}},                   // checked second, use this one.
			},
			lastUsedAddrIndex: 0,
			conn:              poolConn{lastUsed: now},
			found:             true,
			live:              true,
		},
		"multiple_addresses_use_next_dead": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{lastUsed: now.Add(-time.Second)}}}, // previously used
				{address: "B", conns: []poolConn{{inUse: true}}},                     // checked first, all in use.
				{address: "C", conns: []poolConn{{dead: true}}},                      // checked second, use this one.
			},
			lastUsedAddrIndex: 0,
			conn:              poolConn{dead: true},
			found:             true,
			live:              false,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Less(t, testCase.lastUsedAddrIndex, len(testCase.addrConns),
				"lastUsedAddrIndex must be less than number of addresses")

			pool := &Pool{
				addrConns:         testCase.addrConns,
				lastUsedAddrIndex: testCase.lastUsedAddrIndex,
				timeNow: func() time.Time {
					return now
				},
				maxIdleDuration: maxIdleDuration,
			}

			conn, found, live := pool.findNextAvailConn()

			assert.Equal(t, testCase.conn, conn)
			assert.Equal(t, testCase.found, found)
			assert.Equal(t, testCase.live, live)
		})
	}
}

func Test_Pool_newConn(t *testing.T) {
	t.Parallel()

	now := time.Unix(1000, 0)
	timeNow := func() time.Time {
		return now
	}

	dialer, runErr := startLocalTCPServer(t, handleConnCopy)

	testCases := map[string]struct {
		makePool     func(ctrl *gomock.Controller) *Pool
		conn         poolConn
		addrIndex    int
		errMessage   string
		expectedPool *Pool
	}{
		"dial_error": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().NewConnsInc("127.0.0.1:0", outcomeError)
				return &Pool{
					dialer:  dialer,
					metrics: metrics,
					timeNow: timeNow,
					addrConns: []addressConns{
						{address: "127.0.0.1:0"},
					},
				}
			},
			errMessage: "dial tcp 127.0.0.1:0: connect: connection refused",
			// The address has no connection to renew on a later call, so a dead slot
			// is left in its place, see [Pool.reserveDeadSlot].
			expectedPool: &Pool{
				dialer:         dialer,
				oneConnPerAddr: true,
				addrConns: []addressConns{
					{address: "127.0.0.1:0", conns: []poolConn{{
						addrIndex: 0,
						connIndex: 0,
						created:   now,
						lastUsed:  now,
						dead:      true,
					}}},
				},
			},
		},
		"dial_error_for_address_without_connection": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().NewConnsInc("127.0.0.1:0", outcomeError)
				return &Pool{
					dialer:  dialer,
					metrics: metrics,
					timeNow: timeNow,
					addrConns: []addressConns{
						{address: dialer.Addresses()[0], conns: []poolConn{{}}},
						{address: "127.0.0.1:0", conns: []poolConn{}}, // start here
					},
					lastUsedAddrIndex: 0,
				}
			},
			addrIndex:  1,
			errMessage: "dial tcp 127.0.0.1:0: connect: connection refused",
			// The last used address index moves to the dead address, so the next call
			// starts with the address which has a working connection.
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 1,
				oneConnPerAddr:    true,
				addrConns: []addressConns{
					{address: dialer.Addresses()[0], conns: []poolConn{{}}},
					{address: "127.0.0.1:0", conns: []poolConn{{
						addrIndex: 1,
						connIndex: 0,
						created:   now,
						lastUsed:  now,
						dead:      true,
					}}},
				},
			},
		},
		"new_conn_for_next_address_without_conn": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().NewConnsInc(dialer.Addresses()[0], outcomeSuccess)
				metrics.EXPECT().LiveConnInc(dialer.Addresses()[0])
				return &Pool{
					dialer:  dialer,
					metrics: metrics,
					timeNow: timeNow,
					addrConns: []addressConns{
						{address: "previously_used_address", conns: []poolConn{{}}},
						{address: "already_have_one_conn", conns: []poolConn{{}}}, // start here
						{address: dialer.Addresses()[0], conns: []poolConn{}},     // no conns, use this one
						{address: "no_conns_either", conns: []poolConn{}},
					},
				}
			},
			conn: poolConn{
				addrIndex: 2,
				connIndex: 0,
				inUse:     true,
				created:   now,
				lastUsed:  now,
			},
			addrIndex: 2,
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 2,
				addrConns: []addressConns{
					{address: "previously_used_address", conns: []poolConn{{}}},
					{address: "already_have_one_conn", conns: []poolConn{{}}},
					{address: dialer.Addresses()[0], conns: []poolConn{{
						addrIndex: 2,
						connIndex: 0,
						inUse:     true,
						created:   now,
						lastUsed:  now,
					}}},
					{address: "no_conns_either", conns: []poolConn{}},
				},
			},
		},
		"new_conn_for_current_address": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().NewConnsInc(dialer.Addresses()[0], outcomeSuccess)
				metrics.EXPECT().LiveConnInc(dialer.Addresses()[0])
				return &Pool{
					dialer:         dialer,
					metrics:        metrics,
					timeNow:        timeNow,
					oneConnPerAddr: true,
					addrConns: []addressConns{
						{address: "previously_used_address", conns: []poolConn{{}}},
						{address: dialer.Addresses()[0], conns: []poolConn{{}}}, // start here
					},
				}
			},
			conn: poolConn{
				addrIndex: 1,
				connIndex: 1,
				inUse:     true,
				created:   now,
				lastUsed:  now,
			},
			addrIndex: 1,
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 1,
				oneConnPerAddr:    true,
				addrConns: []addressConns{
					{address: "previously_used_address", conns: []poolConn{{}}},
					{address: dialer.Addresses()[0], conns: []poolConn{{}, {
						addrIndex: 1,
						connIndex: 1,
						inUse:     true,
						created:   now,
						lastUsed:  now,
					}}},
				},
			},
		},
		"new_conn_for_next_address": {
			makePool: func(ctrl *gomock.Controller) *Pool {
				metrics := NewMockMetrics(ctrl)
				metrics.EXPECT().NewConnsInc(dialer.Addresses()[0], outcomeSuccess)
				metrics.EXPECT().LiveConnInc(dialer.Addresses()[0])
				return &Pool{
					dialer:         dialer,
					metrics:        metrics,
					timeNow:        timeNow,
					oneConnPerAddr: true,
					addrConns: []addressConns{
						{address: "previously_used_address", conns: []poolConn{{}}},
						{address: "not_min_conns", conns: []poolConn{{}, {}}},   // start here
						{address: dialer.Addresses()[0], conns: []poolConn{{}}}, // pick that one
						{address: "not_min_conns", conns: []poolConn{{}, {}}},
					},
				}
			},
			conn: poolConn{
				addrIndex: 2,
				connIndex: 1,
				inUse:     true,
				created:   now,
				lastUsed:  now,
			},
			addrIndex: 2,
			expectedPool: &Pool{
				dialer:            dialer,
				lastUsedAddrIndex: 2,
				oneConnPerAddr:    true,
				addrConns: []addressConns{
					{address: "previously_used_address", conns: []poolConn{{}}},
					{address: "not_min_conns", conns: []poolConn{{}, {}}}, // start here
					{address: dialer.Addresses()[0], conns: []poolConn{{}, {
						addrIndex: 2,
						connIndex: 1,
						inUse:     true,
						created:   now,
						lastUsed:  now,
					}}},
					{address: "not_min_conns", conns: []poolConn{{}, {}}},
				},
			},
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)

			pool := testCase.makePool(ctrl)

			ctx := context.Background()
			const network = "tcp"
			conn, addrIndex, err := pool.newConn(ctx, network)

			if testCase.errMessage != "" {
				assert.EqualError(t, err, testCase.errMessage)
			} else {
				require.NoError(t, err)
				checkConnCopies(t, conn.Conn)
				conn.Conn = nil // ignore net.Conn comparison
				conn.id = 0
				pool.addrConns[conn.addrIndex].conns[conn.connIndex].Conn = nil
			}
			assert.Equal(t, testCase.conn, conn)
			assert.Equal(t, testCase.addrIndex, addrIndex)
			clearPoolFieldsForComparison(pool)
			assert.Equal(t, testCase.expectedPool, pool)
		})
	}
	select {
	case err := <-runErr:
		require.NoError(t, err)
	default:
	}
}

func Test_Pool_findAddressForNewConn(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		addrConns         []addressConns
		lastUsedAddrIndex int
		addressIndex      int
	}{
		"single_address_no_conns": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{}},
			},
			lastUsedAddrIndex: 0,
			addressIndex:      0,
		},
		"single_address_with_conns": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{}}},
			},
			lastUsedAddrIndex: 0,
			addressIndex:      0,
		},
		"addresses_with_no_conn_last_index_0": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{}},
				{address: "B", conns: []poolConn{}},
				{address: "C", conns: []poolConn{}},
			},
			lastUsedAddrIndex: 0,
			addressIndex:      1,
		},
		"addresses_with_no_conn_last_index_last": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{}},
				{address: "B", conns: []poolConn{}},
				{address: "C", conns: []poolConn{}},
			},
			lastUsedAddrIndex: 2,
			addressIndex:      0,
		},
		"addresses_with_one_conn_last_index_0": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{}}},
				{address: "B", conns: []poolConn{{}}},
				{address: "C", conns: []poolConn{{}}},
			},
			lastUsedAddrIndex: 0,
			addressIndex:      1,
		},
		"addresses_with_different_conns_last_index_0": {
			addrConns: []addressConns{
				{address: "A", conns: []poolConn{{}}},
				{address: "B", conns: []poolConn{{}, {}}},
				{address: "C", conns: []poolConn{{}, {}, {}}},
				{address: "D", conns: []poolConn{{}}},
				{address: "E", conns: []poolConn{{}, {}}},
			},
			lastUsedAddrIndex: 0,
			addressIndex:      3,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Less(t, testCase.lastUsedAddrIndex, len(testCase.addrConns),
				"lastUsedAddrIndex must be less than number of addresses")

			pool := &Pool{
				addrConns:         testCase.addrConns,
				lastUsedAddrIndex: testCase.lastUsedAddrIndex,
			}

			addressIndex := pool.findAddressForNewConn()

			assert.Equal(t, testCase.addressIndex, addressIndex)
		})
	}
}

type blockingTestDialer struct {
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (d *blockingTestDialer) Addresses() []string {
	return []string{"127.0.0.1:853"}
}

func (d *blockingTestDialer) Dial(_ context.Context, _, _ string) (net.Conn, error) {
	d.once.Do(func() { close(d.started) })
	<-d.resume
	conn1, conn2 := net.Pipe()
	_ = conn2.Close()
	return conn1, nil
}

func Test_Pool_newConn_preserves_concurrent_updates(t *testing.T) {
	t.Parallel()

	dialer := &blockingTestDialer{
		started: make(chan struct{}),
		resume:  make(chan struct{}),
	}

	ctrl := gomock.NewController(t)
	metrics := NewMockMetrics(ctrl)
	metrics.EXPECT().NewConnsInc("127.0.0.1:853", outcomeSuccess)
	metrics.EXPECT().LiveConnInc("127.0.0.1:853")

	pool := &Pool{
		dialer:  dialer,
		metrics: metrics,
		timeNow: func() time.Time { return time.Unix(0, 0) },
		addrConns: []addressConns{{
			address: "127.0.0.1:853",
			conns: []poolConn{{
				Conn:      &noopConn{},
				addrIndex: 0,
				connIndex: 0,
			}},
		}},
	}

	errCh := make(chan error, 1)
	go func() {
		conn, _, err := pool.newConn(context.Background(), "tcp")
		if err == nil {
			_ = conn.Close()
		}
		errCh <- err
	}()

	<-dialer.started

	pool.mutex.Lock()
	pool.addrConns[0].conns = append(pool.addrConns[0].conns, poolConn{
		Conn:      &noopConn{},
		addrIndex: 0,
		connIndex: 1,
	})
	pool.mutex.Unlock()

	close(dialer.resume)

	select {
	case err := <-errCh:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("newConn did not return")
	}

	pool.mutex.Lock()
	defer pool.mutex.Unlock()
	require.Len(t, pool.addrConns[0].conns, 3)
	assert.Equal(t, 0, pool.addrConns[0].conns[2].addrIndex)
	assert.Equal(t, 2, pool.addrConns[0].conns[2].connIndex)
}
