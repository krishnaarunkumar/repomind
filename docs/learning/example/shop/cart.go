package shop

// Cart holds prices in cents.
type Cart struct{ prices []int }

// Default is created when the package loads, outside any function.
var Default = NewCart(100)

func NewCart(prices ...int) *Cart { return &Cart{prices: prices} }

// Total is the amount to pay.
func (c *Cart) Total() int { return addTax(c.subtotal()) }

func (c *Cart) subtotal() int {
	sum := 0
	for _, p := range c.prices {
		sum += p
	}
	return sum
}

func addTax(cents int) int { return cents * 118 / 100 }
