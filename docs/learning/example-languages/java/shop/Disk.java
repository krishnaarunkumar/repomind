package shop;

class Disk implements Store {
    public void put(Order order) {
        order.total();
        order.total(2);
    }
}
