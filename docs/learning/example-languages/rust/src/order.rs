pub struct Order {
    pub price: u32,
}

impl Order {
    pub fn total(&self) -> u32 {
        self.price
    }
}
