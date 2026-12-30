package account

import (
	"context"
	"net/netip"
	"strings"

	"google.golang.org/grpc/metadata"
)

const ipv6NetworkBits = 64

func clientAddress(ctx context.Context, trustedProxies int) string {
	forwarded := metadata.ValueFromIncomingContext(ctx, "x-forwarded-for")
	if len(forwarded) == 0 {
		return ""
	}
	hops := strings.Split(forwarded[len(forwarded)-1], ",")
	address, err := netip.ParseAddr(strings.TrimSpace(hops[max(len(hops)-1-trustedProxies, 0)]))
	if err != nil {
		return ""
	}
	address = address.Unmap().WithZone("")
	if address.Is4() {
		return address.String()
	}
	network, err := address.Prefix(ipv6NetworkBits)
	if err != nil {
		return ""
	}
	return network.String()
}
