package powerctl

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxChannel       = 255
	maxHueDegrees    = 360
	maxPercent       = 100
	hueSectorDegrees = 60.0
	megaScale        = 1e6
)

var (
	hexPattern   = regexp.MustCompile(`^#([0-9a-f]{3}|[0-9a-f]{6})$`)
	rgbPattern   = regexp.MustCompile(`^rgb\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*\)$`)
	hsbPattern   = regexp.MustCompile(`^hsb\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*\)$`)
	kelvinFormat = regexp.MustCompile(`^(\d+)k$`)
	levelFormat  = regexp.MustCompile(`^([+-]?)(\d+)%?$`)
)

// ParseColor parses a raw color value: #rgb, #rrggbb, rgb(r,g,b), hsb(h,s,v) or NNNNK.
// Named colors are resolved by the caller before this is reached.
func ParseColor(word string) (Color, error) {
	text := strings.ToLower(strings.TrimSpace(word))

	if match := hexPattern.FindStringSubmatch(text); match != nil {
		return parseHex(match[1]), nil
	}
	if match := rgbPattern.FindStringSubmatch(text); match != nil {
		channels, err := parseBoundedInts(match[1:], maxChannel, "rgb", word)
		if err != nil {
			return Color{}, err
		}
		return Color{RGB: &RGB{uint8(channels[0]), uint8(channels[1]), uint8(channels[2])}}, nil
	}
	if match := hsbPattern.FindStringSubmatch(text); match != nil {
		return parseHSB(match[1:], word)
	}
	if match := kelvinFormat.FindStringSubmatch(text); match != nil {
		kelvin, err := strconv.Atoi(match[1])
		if err != nil || kelvin < MinKelvin || kelvin > MaxKelvin {
			return Color{}, fmt.Errorf("color %q: kelvin must be %d-%d", word, MinKelvin, MaxKelvin)
		}
		return Color{Kelvin: &kelvin}, nil
	}
	return Color{}, fmt.Errorf("color %q: expected #rrggbb, rgb(r,g,b), hsb(h,s,v) or NNNNK", word)
}

func parseHex(digits string) Color {
	if len(digits) == 3 {
		digits = string([]byte{digits[0], digits[0], digits[1], digits[1], digits[2], digits[2]})
	}
	// The pattern already guarantees six valid hex digits.
	value, err := strconv.ParseUint(digits, 16, 32)
	if err != nil {
		panic(err)
	}
	return Color{RGB: &RGB{uint8(value >> 16), uint8(value >> 8), uint8(value)}}
}

func parseBoundedInts(fields []string, limit int, kind, original string) ([]int, error) {
	values := make([]int, len(fields))
	for index, field := range fields {
		value, err := strconv.Atoi(field)
		if err != nil || value > limit {
			return nil, fmt.Errorf("color %q: %s component %q out of range 0-%d", original, kind, field, limit)
		}
		values[index] = value
	}
	return values, nil
}

func parseHSB(fields []string, original string) (Color, error) {
	hue, err := strconv.Atoi(fields[0])
	if err != nil || hue > maxHueDegrees {
		return Color{}, fmt.Errorf("color %q: hue out of range 0-%d", original, maxHueDegrees)
	}
	percents, err := parseBoundedInts(fields[1:], maxPercent, "hsb", original)
	if err != nil {
		return Color{}, err
	}
	red, green, blue := hsbToRGB(float64(hue), float64(percents[0])/maxPercent, float64(percents[1])/maxPercent)
	return Color{RGB: &RGB{red, green, blue}}, nil
}

// hsbToRGB uses the standard six-sector conversion; 360 degrees wraps to 0.
func hsbToRGB(hue, saturation, brightness float64) (uint8, uint8, uint8) {
	chroma := brightness * saturation
	sector := math.Mod(hue, maxHueDegrees) / hueSectorDegrees
	second := chroma * (1 - math.Abs(math.Mod(sector, 2)-1))
	offset := brightness - chroma

	var red, green, blue float64
	switch int(sector) {
	case 0:
		red, green, blue = chroma, second, 0
	case 1:
		red, green, blue = second, chroma, 0
	case 2:
		red, green, blue = 0, chroma, second
	case 3:
		red, green, blue = 0, second, chroma
	case 4:
		red, green, blue = second, 0, chroma
	default:
		red, green, blue = chroma, 0, second
	}
	scale := func(channel float64) uint8 {
		return uint8(math.Round((channel + offset) * maxChannel))
	}
	return scale(red), scale(green), scale(blue)
}

// ParseLevel parses a raw brightness value: 40, 40%, +10 or -10%.
// Named levels are resolved by the caller before this is reached.
func ParseLevel(word string) (Level, error) {
	match := levelFormat.FindStringSubmatch(strings.TrimSpace(word))
	if match == nil {
		return Level{}, fmt.Errorf("level %q: expected 1-100, 40%%, +10 or -10%%", word)
	}
	percent, err := strconv.Atoi(match[2])
	if err != nil {
		return Level{}, fmt.Errorf("level %q: %w", word, err)
	}
	relative := match[1] != ""

	if percent == 0 {
		if relative {
			return Level{}, fmt.Errorf("level %q: a relative change of 0 does nothing", word)
		}
		return Level{}, fmt.Errorf("level %q: 0 is not a brightness, use off", word)
	}
	if percent > maxPercent {
		return Level{}, fmt.Errorf("level %q: must be at most %d", word, maxPercent)
	}
	if match[1] == "-" {
		percent = -percent
	}
	return Level{Percent: percent, Relative: relative}, nil
}

// looksLikeRawColor is true for any well-formed raw color, in range or not,
// so a vocabulary name can never shadow a raw value.
func looksLikeRawColor(word string) bool {
	text := strings.ToLower(strings.TrimSpace(word))
	return hexPattern.MatchString(text) || rgbPattern.MatchString(text) ||
		hsbPattern.MatchString(text) || kelvinFormat.MatchString(text)
}

// looksLikeRawLevel is true for any well-formed raw level, in range or not.
func looksLikeRawLevel(word string) bool {
	return levelFormat.MatchString(strings.TrimSpace(word))
}

// KelvinToMireds converts a color temperature to mireds, the unit lighting devices use.
func KelvinToMireds(kelvin int) int {
	return int(math.Round(megaScale / float64(kelvin)))
}

// MiredsToKelvin is the inverse of KelvinToMireds, rounded to the nearest kelvin.
func MiredsToKelvin(mireds int) int {
	return int(math.Round(megaScale / float64(mireds)))
}
