package recorddrop

//go:generate mockgen -destination=mocks_test.go -package $GOPACKAGE . Logger,Metrics
//go:generate mockgen -destination=mocks_dns_test.go -package $GOPACKAGE github.com/miekg/dns ResponseWriter
