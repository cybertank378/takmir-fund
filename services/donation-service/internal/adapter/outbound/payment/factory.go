package payment

import (
	"fmt"
	"strings"

	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

// PaymentGatewayFactory selects a PaymentGatewayPort by payment method routing rules
// (e.g. QRIS -> XENDIT, VA_BCA -> MIDTRANS) or explicitly by provider name.
type PaymentGatewayFactory struct {
	adapters        map[entity.PaymentProviderName]port.PaymentGatewayPort
	methodRouting   map[string]entity.PaymentProviderName
	defaultProvider entity.PaymentProviderName
}

// NewPaymentGatewayFactory builds a routing factory from registered adapters and method-to-provider rules.
func NewPaymentGatewayFactory(
	defaultProvider entity.PaymentProviderName,
	methodRouting map[string]entity.PaymentProviderName,
	adapters ...port.PaymentGatewayPort,
) *PaymentGatewayFactory {
	reg := make(map[entity.PaymentProviderName]port.PaymentGatewayPort, len(adapters))
	for _, a := range adapters {
		if a != nil {
			reg[a.ProviderName()] = a
		}
	}
	normRoutes := make(map[string]entity.PaymentProviderName, len(methodRouting))
	for m, p := range methodRouting {
		normRoutes[strings.ToUpper(strings.TrimSpace(m))] = p
	}
	return &PaymentGatewayFactory{
		adapters:        reg,
		methodRouting:   normRoutes,
		defaultProvider: defaultProvider,
	}
}

// ParseRoutingEnv parses a comma-separated routing string such as "QRIS=XENDIT,VA_BCA=MIDTRANS".
func ParseRoutingEnv(raw string) map[string]entity.PaymentProviderName {
	out := make(map[string]entity.PaymentProviderName)
	for _, pair := range strings.Split(raw, ",") {
		kv := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(kv) != 2 {
			continue
		}
		method := strings.ToUpper(strings.TrimSpace(kv[0]))
		prov := entity.PaymentProviderName(strings.ToUpper(strings.TrimSpace(kv[1])))
		if method != "" && prov != "" {
			out[method] = prov
		}
	}
	return out
}

// ForMethod returns the configured PaymentGatewayPort for a given paymentMethod (e.g. "QRIS", "VA_BCA").
func (f *PaymentGatewayFactory) ForMethod(paymentMethod string) (port.PaymentGatewayPort, error) {
	method := strings.ToUpper(strings.TrimSpace(paymentMethod))
	providerName, ok := f.methodRouting[method]
	if !ok {
		providerName = f.defaultProvider
	}
	return f.ByProvider(providerName)
}

// ByProvider returns the PaymentGatewayPort for an explicit provider name (used by webhook handlers).
func (f *PaymentGatewayFactory) ByProvider(provider entity.PaymentProviderName) (port.PaymentGatewayPort, error) {
	adapter, ok := f.adapters[provider]
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrUnsupportedProvider, provider)
	}
	return adapter, nil
}
