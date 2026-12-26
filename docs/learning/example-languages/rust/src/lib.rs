mod order;
pub use order::Order;

pub struct Till {
    orders: Vec<Order>,
}

impl Till {
    pub fn sum(&self) -> u32 {
        let mut sum = 0;
        for order in self.orders.iter() {
            sum += order.total();
        }
        sum
    }

    pub fn largest(&self) -> u32 {
        self.orders.iter().map(|order| order.total()).max().unwrap_or(0)
    }
}
