package server

//go:generate mockgen -destination=mocks_test.go -package $GOPACKAGE . Dialer,PoolMetrics,Logger,Middleware
//go:generate mockgen -destination=mocks_integration_test.go -package $GOPACKAGE -source interfaces_integration_test.go
//go:generate mockgen -destination=mocks_local_test.go -package $GOPACKAGE -source interfaces_local.go
//go:generate mockgen -write_package_comment=false -destination=mocks_dns_test.go -package $GOPACKAGE github.com/miekg/dns ResponseWriter
