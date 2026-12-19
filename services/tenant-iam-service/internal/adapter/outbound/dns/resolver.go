package dns

import (
	"context"
	"net"
	"time"
)

// NetDNSResolver implements port.DNSResolverPort using Go's standard net.Resolver
// with a bounded per-lookup timeout (default 4s).
type NetDNSResolver struct {
	resolver *net.Resolver
	timeout  time.Duration
}

// NewNetDNSResolver constructs a NetDNSResolver with a 4-second default timeout.
func NewNetDNSResolver(timeout time.Duration) *NetDNSResolver {
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	return &NetDNSResolver{
		resolver: net.DefaultResolver,
		timeout:  timeout,
	}
}

func (r *NetDNSResolver) LookupCNAME(ctx context.Context, host string) (string, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return r.resolver.LookupCNAME(lookupCtx, host)
}

func (r *NetDNSResolver) LookupTXT(ctx context.Context, host string) ([]string, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return r.resolver.LookupTXT(lookupCtx, host)
}
