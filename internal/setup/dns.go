package setup

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/qdm12/dns/v2/internal/config"
	"github.com/qdm12/dns/v2/pkg/metrics/prometheus"
	cachemiddleware "github.com/qdm12/dns/v2/pkg/middlewares/cache"
	filtermiddleware "github.com/qdm12/dns/v2/pkg/middlewares/filter"
	"github.com/qdm12/dns/v2/pkg/middlewares/localdns"
	recorddrop "github.com/qdm12/dns/v2/pkg/middlewares/recorddrop"
	"github.com/qdm12/dns/v2/pkg/middlewares/substituter"
	"github.com/qdm12/dns/v2/pkg/server"
	"github.com/qdm12/log"
)

type Service interface {
	String() string
	Start(ctx context.Context) (runError <-chan error, startErr error)
	Stop() (err error)
	ListeningAddress() (netip.AddrPort, error)
}

func DNS(userSettings config.Settings, ipv6Support bool, //nolint:ireturn
	cache Cache, filter Filter, loggerConstructor LoggerConstructor,
	promRegistry PrometheusRegistry,
) (server Service, err error) {
	commonPrometheus := prometheus.Settings{
		Prefix:   *userSettings.Metrics.Prometheus.Subsystem,
		Registry: promRegistry,
	}

	middlewares, err := setupMiddlewares(userSettings, cache,
		filter, loggerConstructor, commonPrometheus)
	if err != nil {
		return nil, fmt.Errorf("setting up middlewares: %w", err)
	}

	switch userSettings.Upstream {
	case "dot":
		return setupDoT(userSettings, ipv6Support, middlewares,
			loggerConstructor, commonPrometheus)
	case "doh":
		return setupDoH(userSettings, ipv6Support, middlewares,
			loggerConstructor, commonPrometheus)
	case "plain":
		return setupPlain(userSettings, ipv6Support, middlewares,
			loggerConstructor, commonPrometheus)
	default:
		panic("unknown upstream: " + userSettings.Upstream)
	}
}

func setupMiddlewares(userSettings config.Settings, cache Cache,
	filter Filter, loggerConstructor log.ChildConstructor, commonPrometheus prometheus.Settings) (
	middlewares []Middleware, err error,
) {
	cacheMiddleware, err := cachemiddleware.New(cachemiddleware.Settings{Cache: cache})
	if err != nil {
		return nil, fmt.Errorf("creating cache middleware: %w", err)
	}
	middlewares = append(middlewares, cacheMiddleware)

	dropMetrics, err := recordDropMetrics(userSettings.Metrics.Type, commonPrometheus)
	if err != nil {
		return nil, fmt.Errorf("record drop metrics: %w", err)
	}
	recordDropMiddleware, err := recorddrop.New(recorddrop.Settings{
		DropRecordTypes: userSettings.DropRecordTypes,
		Logger:          BuildMessageLogger(loggerConstructor.New(log.SetComponent("record drop"))),
		Metrics:         dropMetrics,
	})
	if err != nil {
		return nil, fmt.Errorf("creating record drop middleware: %w", err)
	}
	// The record drop middleware wraps the cache middleware so dropped
	// queries never reach upstream, and is itself wrapped by the filter
	// middleware so blocked hostnames are refused before being dropped.
	middlewares = append(middlewares, recordDropMiddleware)

	filterMiddleware, err := filtermiddleware.New(filtermiddleware.Settings{Filter: filter})
	if err != nil {
		return nil, fmt.Errorf("creating filter middleware: %w", err)
	}
	// Note the filter middleware must be wrapping the cache middleware
	// to catch filtered responses found from the cache.
	middlewares = append(middlewares, filterMiddleware)

	if *userSettings.LocalDNS.Enabled {
		// The exclusions are set again because the middleware selects the system
		// nameservers itself when the configuration found none, and it cannot
		// know which addresses are answered by this program.
		serverExclusions := config.LocalDNSServerExclusions(*userSettings.ListeningAddress)
		localDNSMiddleware, err := localdns.New(localdns.Settings{
			Resolvers:                userSettings.LocalDNS.Resolvers, // possibly auto-detected
			PublicNameserversAsLocal: userSettings.LocalDNS.PublicNameserversAsLocal,
			ExcludeOwnIPv4Addresses:  serverExclusions.ExcludeOwnIPv4Addresses,
			ExcludeOwnIPv6Addresses:  serverExclusions.ExcludeOwnIPv6Addresses,
			ExcludeAddresses:         serverExclusions.ExcludeAddresses,
			Logger:                   loggerConstructor.New(log.SetComponent("local redirector")),
		})
		if err != nil {
			return nil, fmt.Errorf("creating local DNS middleware: %w", err)
		}
		// Place after cache middleware, since we want to avoid caching for local
		// hostnames that may change regularly.
		middlewares = append(middlewares, localDNSMiddleware)
	}

	substituterMiddleware, err := substituter.New(userSettings.Substituter)
	if err != nil {
		return nil, fmt.Errorf("creating substituter middleware: %w", err)
	}
	// Place after cache middleware, since we want to avoid caching for substitutions
	// that may change suddenly.
	middlewares = append(middlewares, substituterMiddleware)

	metricsMiddleware, err := middlewareMetrics(userSettings.Metrics.Type,
		commonPrometheus)
	if err != nil {
		return nil, fmt.Errorf("middleware metrics: %w", err)
	}
	middlewares = append(middlewares, metricsMiddleware)

	// Log middleware should be one of the top most middlewares
	// so it actually calls `.WriteMsg` on an actual dns.ResponseWriter
	// writing to the network. Having it as the last element of the
	// middlewares slice achieves this.
	logMiddleware, err := logMiddleware(userSettings.MiddlewareLog)
	if err != nil {
		return nil, fmt.Errorf("log middleware: %w", err)
	}
	middlewares = append(middlewares, logMiddleware)

	return middlewares, nil
}

func setupDoT(userSettings config.Settings, ipv6Support bool,
	middlewares []Middleware, loggerConstructor LoggerConstructor,
	commonPrometheus prometheus.Settings,
) (server *server.Server, err error) {
	logger := loggerConstructor.New(log.SetComponent("DNS over TLS"))
	dotMetrics, err := dotMetrics(userSettings.Metrics.Type, commonPrometheus)
	if err != nil {
		return nil, fmt.Errorf("DoT metrics: %w", err)
	}
	poolMetrics, err := poolMetrics(userSettings.Metrics.Type, commonPrometheus)
	if err != nil {
		return nil, fmt.Errorf("pool metrics: %w", err)
	}

	return dotServer(userSettings, ipv6Support, middlewares,
		logger, dotMetrics, poolMetrics)
}

func setupDoH(userSettings config.Settings, ipv6Support bool,
	middlewares []Middleware, loggerConstructor LoggerConstructor,
	commonPrometheus prometheus.Settings,
) (server *server.Server, err error) {
	logger := loggerConstructor.New(log.SetComponent("DNS over HTTPS"))
	dohMetrics, err := dohMetrics(userSettings.Metrics.Type, commonPrometheus)
	if err != nil {
		return nil, fmt.Errorf("DoH metrics: %w", err)
	}
	poolMetrics, err := poolMetrics(userSettings.Metrics.Type, commonPrometheus)
	if err != nil {
		return nil, fmt.Errorf("pool metrics: %w", err)
	}

	return dohServer(userSettings, ipv6Support, middlewares,
		logger, dohMetrics, poolMetrics)
}

func setupPlain(userSettings config.Settings, ipv6Support bool,
	middlewares []Middleware, loggerConstructor LoggerConstructor,
	commonPrometheus prometheus.Settings,
) (server *server.Server, err error) {
	logger := loggerConstructor.New(log.SetComponent("plaintext DNS"))
	plainMetrics, err := plainMetrics(userSettings.Metrics.Type, commonPrometheus)
	if err != nil {
		return nil, fmt.Errorf("plain DNS metrics: %w", err)
	}
	return plainServer(userSettings, ipv6Support, middlewares,
		logger, plainMetrics)
}
