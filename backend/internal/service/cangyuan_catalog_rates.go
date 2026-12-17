package service

import (
	"regexp"
	"strconv"
	"strings"
)

type cyPriceTier struct {
	Label     string  `json:"label"`
	UnitPrice float64 `json:"unit_price"`
}

type cangyuanPixelLimits struct {
	Max1K int64 `json:"max_1k"`
	Max2K int64 `json:"max_2k"`
}

// Old jobs have no limits. Also keep the original sales boundary between
// adjacent sizes when the supplier sells them at a single price.
func defaultCangyuanPixelLimits() *cangyuanPixelLimits {
	return &cangyuanPixelLimits{Max1K: 1_500_000, Max2K: 4_500_000}
}

func isCangyuanPremium(quality string) bool {
	return quality == "xhigh" || quality == "max"
}

func (ch CangyuanChannel) pixelLimits(quality string) *cangyuanPixelLimits {
	if isCangyuanPremium(quality) && ch.PremiumLimits != nil {
		return ch.PremiumLimits
	}
	return ch.PixelLimits
}

func (limits *cangyuanPixelLimits) tier(size string) (string, bool) {
	w, h, err := parseCangyuanImageSize(size)
	if err != nil || w <= 0 || h <= 0 {
		return "", false
	}
	if limits == nil {
		limits = defaultCangyuanPixelLimits()
	}
	pixels := int64(w) * int64(h)
	switch {
	case pixels > limits.Max2K:
		return "4K", true
	case pixels > limits.Max1K:
		return "2K", true
	default:
		return "1K", true
	}
}

// Read only quality conditions, descending pixel comparisons and constant
// per-image prices. Never execute a provider expression.
const cyQualityTest = `param\s*\(\s*"quality"\s*\)\s*==\s*"(max|xhigh)"`

var (
	cyPremiumTest = regexp.MustCompile(`^\(\s*` + cyQualityTest + `\s*\|\|\s*` + cyQualityTest + `\s*\)\s*\?`)
	cyPixelTest   = regexp.MustCompile(`^out_px\s*(>=?)\s*([0-9]+)\s*\?`)
	cyTierPrice   = regexp.MustCompile(`^tier\s*\(\s*"([^"\\\r\n]+)"\s*,\s*img_n\s*\*\s*([0-9]+(?:\.[0-9]+)?)\s*\)`)
)

type cyRateParser struct {
	rest   string
	labels map[string]float64
}

func (p *cyRateParser) consume(token string) bool {
	if !strings.HasPrefix(p.rest, token) {
		return false
	}
	p.rest = strings.TrimSpace(p.rest[len(token):])
	return true
}

func (ch *CangyuanChannel) loadPixelRates(expr string, tiers []cyPriceTier) bool {
	p := cyRateParser{rest: strings.TrimSpace(expr), labels: make(map[string]float64)}
	ch.Prices = make(map[string]float64)
	if test := cyPremiumTest.FindStringSubmatch(p.rest); test != nil {
		if test[1] == test[2] {
			return false
		}
		p.consume(test[0])
		ch.PremiumLimits = p.readScale(ch.Prices, " xhigh")
		if ch.PremiumLimits == nil || !p.consume(":") {
			return false
		}
	}
	ch.PixelLimits = p.readScale(ch.Prices, "")
	if ch.PixelLimits == nil || p.rest != "" {
		return false
	}
	// Older catalogs include only ordinary prices in the display table.
	// Every supplied entry must agree with its expression leaf.
	for _, row := range tiers {
		if row.UnitPrice <= 0 || p.labels[row.Label] != row.UnitPrice {
			return false
		}
	}
	return true
}

// Each comparison must separate two standard sizes. Return the index of
// the first size above it, or zero for the final unconditional price.
func (p *cyRateParser) readBoundary(limits *cangyuanPixelLimits) (int, bool) {
	test := cyPixelTest.FindStringSubmatch(p.rest)
	if test == nil {
		return 0, true
	}
	p.consume(test[0])
	limit, err := strconv.ParseInt(test[2], 10, 64)
	if err != nil {
		return 0, false
	}
	if test[1] == ">=" {
		limit--
	}
	switch {
	case limit >= 2048*2048 && limit < 3840*2160:
		limits.Max2K = limit
		return 2, true
	case limit >= 1024*1024 && limit < 2048*2048:
		limits.Max1K = limit
		return 1, true
	default:
		return 0, false
	}
}

// Expand a single purchase price to all sizes covered by that branch.
func (p *cyRateParser) readScale(prices map[string]float64, suffix string) *cangyuanPixelLimits {
	wrapped := p.consume("(")
	limits := defaultCangyuanPixelLimits()
	sizes := []string{"1K", "2K", "4K"}
	end := len(sizes)
	var previous float64
	for end > 0 {
		start, ok := p.readBoundary(limits)
		leaf := cyTierPrice.FindStringSubmatch(p.rest)
		if !ok || start >= end || leaf == nil {
			return nil
		}
		p.consume(leaf[0])
		price, err := strconv.ParseFloat(leaf[2], 64)
		// Automatic dimensions reserve the largest tier.
		if err != nil || price <= 0 || (previous > 0 && price > previous) {
			return nil
		}
		if existing, ok := p.labels[leaf[1]]; ok && existing != price {
			return nil
		}
		p.labels[leaf[1]] = price
		for _, size := range sizes[start:end] {
			prices[size+suffix] = price
		}
		previous, end = price, start
		if end > 0 && !p.consume(":") {
			return nil
		}
	}
	if wrapped && !p.consume(")") {
		return nil
	}
	return limits
}
