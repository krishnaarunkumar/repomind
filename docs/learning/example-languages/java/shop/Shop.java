package shop;

class Shop {
    void save(Store store, Order order) {
        store.put(order);
    }

    void saveToDisk(Order order) {
        new Disk().put(order);
    }
}
