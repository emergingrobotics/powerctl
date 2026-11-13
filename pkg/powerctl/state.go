package powerctl

import "fmt"

const (
	MinKelvin = 1000
	MaxKelvin = 10000
)

// RGB is an 8-bit-per-channel color.
type RGB struct{ R, G, B uint8 }

// Hex returns the lowercase #rrggbb form.
func (c RGB) Hex() string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// Color is exactly one of an RGB value or a color temperature in kelvin.
type Color struct {
	RGB    *RGB
	Kelvin *int
}

// String returns #rrggbb or, for a color temperature, for example 2700K.
func (c Color) String() string {
	if (c.RGB == nil) == (c.Kelvin == nil) {
		panic("powerctl: Color must have exactly one of RGB or Kelvin set")
	}
	if c.RGB != nil {
		return c.RGB.Hex()
	}
	return fmt.Sprintf("%dK", *c.Kelvin)
}

// Level is a brightness request. When Relative is true, Percent is a signed delta.
type Level struct {
	Percent  int
	Relative bool
}

// String returns 40% for an absolute level or +10% for a relative one.
func (l Level) String() string {
	if l.Relative {
		return fmt.Sprintf("%+d%%", l.Percent)
	}
	return fmt.Sprintf("%d%%", l.Percent)
}

// State is a thing's reported state. Nil pointers mean the driver cannot report that attribute.
type State struct {
	On         bool
	Brightness *int
	Color      *RGB
	Kelvin     *int
	PowerW     *float64
}
