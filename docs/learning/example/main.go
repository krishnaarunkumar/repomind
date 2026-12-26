package main

import (
	"fmt"

	"example.com/shop/shop"
)

func main() {
	cart := shop.NewCart(250, 750)
	fmt.Println(cart.Total())
	shop.Announce(shop.Email{})
}
