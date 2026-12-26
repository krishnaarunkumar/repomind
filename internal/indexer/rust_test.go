package indexer_test

import "testing"

func TestRustCallResolution(t *testing.T) {
	runResolutionCases(t, []resolutionCase{
		{"modules, re-exports and crates", map[string]string{
			"Cargo.toml":             "[workspace]\nmembers = [\"crates/*\"]\n",
			"crates/shop/Cargo.toml": "[package]\nname = \"shop-app\"\n\n[dependencies]\ntools = { path = \"../kit\", package = \"my-kit\" }\nserde = \"1\"\n",
			"crates/kit/Cargo.toml":  "[package]\nname = \"my-kit\"\n",
			"crates/kit/src/lib.rs":  "mod deep;\npub use deep::inner::fast as quick;\npub fn plain() {}\n",
			"crates/kit/src/deep/mod.rs": `pub mod inner;
pub fn twin() {}
`,
			"crates/kit/src/deep/inner.rs": "pub fn fast() { super::twin(); crate::plain(); }\n",
			"crates/shop/src/lib.rs":       "pub mod cart;\npub fn open() {}\n",
			"crates/shop/src/cart.rs":      "pub fn total() { crate::open(); }\npub mod nested { pub fn low() { super::total(); } }\n",
			"crates/shop/src/main.rs": `use shop_app::{cart::{self, nested::low}, open};
use tools::*;
mod local;
fn plain_local() {}
fn main() {
    open();
    cart::total();
    low();
    quick();
    tools::plain();
    plain_local();
    local::twin();
    serde::go();
    let open = || 1;
    open();
}
`,
			"crates/shop/src/local.rs": "pub fn twin() {}\n",
		}, map[string]string{
			"crates/kit/src/deep/inner.rs:1 kit::deep::twin": "confirmed", "crates/kit/src/deep/inner.rs:1 kit::plain": "confirmed",
			"crates/shop/src/cart.rs:1 shop::open": "confirmed", "crates/shop/src/cart.rs:2 shop::cart::total": "confirmed",
			"crates/shop/src/main.rs:6 shop::open": "confirmed", "crates/shop/src/main.rs:7 shop::cart::total": "confirmed", "crates/shop/src/main.rs:8 shop::cart::nested::low": "confirmed",
			"crates/shop/src/main.rs:9 kit::deep::inner::fast": "confirmed", "crates/shop/src/main.rs:10 kit::plain": "confirmed", "crates/shop/src/main.rs:11 shop::plain_local": "confirmed",
			"crates/shop/src/main.rs:12 shop::local::twin": "confirmed",
		}},

		{"types, fields and traits", map[string]string{
			"Cargo.toml": "[package]\nname = \"app\"\n",
			"src/lib.rs": `use std::sync::Arc;
pub struct Order { id: u32 }
impl Order {
    pub fn new() -> Self { Self { id: 1 } }
    pub fn total(&self) -> u32 { 1 }
}
pub trait Store {
    fn put(&self, o: &Order);
    fn twice(&self, o: &Order) { self.put(o); }
}
pub struct Disk;
impl Store for Disk { fn put(&self, o: &Order) { o.total(); } }
pub struct Memory;
impl Store for Memory { fn put(&self, _: &Order) {} fn twice(&self, _: &Order) {} }
pub struct Shop { store: Arc<dyn Store>, disk: Disk, orders: Vec<Order> }
impl Shop {
    fn first(&self) -> Option<&Order> { self.orders.first() }
    fn run(&self) {
        self.store.put(&Order::new());
        self.store.twice(&self.orders[0]);
        self.disk.put(&self.orders[0]);
        self.disk.twice(&self.orders[0]);
        for o in self.orders.iter() { o.total(); }
        if let Some(o) = self.first() { o.total(); }
        println!("{}", self.first().unwrap().total());
        strange!(self.disk.put(1));
        self.missing();
        self.orders.iter().map(|o| o.total()).sum::<u32>();
        self.disk.clone();
    }
}
fn generic<T: Store>(s: &T, o: &Order) { s.put(o); }
`,
		}, map[string]string{
			"src/lib.rs:9 crate::Store::put": "confirmed", "src/lib.rs:9 crate::Disk::put": "probable", "src/lib.rs:9 crate::Memory::put": "probable",
			"src/lib.rs:12 crate::Order::total": "confirmed", "src/lib.rs:19 crate::Order::new": "confirmed", "src/lib.rs:19 crate::Store::put": "confirmed",
			"src/lib.rs:20 crate::Store::twice": "probable", "src/lib.rs:20 crate::Memory::twice": "probable",
			"src/lib.rs:21 crate::Disk::put": "confirmed", "src/lib.rs:22 crate::Store::twice": "confirmed", "src/lib.rs:23 crate::Order::total": "confirmed",
			"src/lib.rs:24 crate::Shop::first": "confirmed", "src/lib.rs:24 crate::Order::total": "confirmed",
			"src/lib.rs:25 crate::Shop::first": "confirmed", "src/lib.rs:25 crate::Order::total": "confirmed",
			"src/lib.rs:26 crate::Disk::put": "probable", "src/lib.rs:28 crate::Order::total": "probable", "src/lib.rs:32 crate::Store::put": "confirmed",
		}},

		{"async results and functions used as values", map[string]string{
			"Cargo.toml": "[package]\nname = \"app\"\n",
			"src/lib.rs": `pub struct Request;
pub struct Reply;
impl Request { fn json(&self) {} }
impl Reply { fn json(&self) {} async fn load() -> Self { Reply } }
impl std::future::IntoFuture for Request { type Output = Reply; }
fn send() -> Request { Request }
async fn handle() {}
async fn run() {
    let r = send().await;
    r.json();
    send().json();
    let l = Reply::load().await;
    l.json();
    Reply::load().json();
    handle.into_service();
}
`,
		}, map[string]string{
			"src/lib.rs:9 crate::send": "confirmed", "src/lib.rs:11 crate::send": "confirmed", "src/lib.rs:11 crate::Request::json": "confirmed",
			"src/lib.rs:12 crate::Reply::load": "confirmed", "src/lib.rs:13 crate::Reply::json": "confirmed", "src/lib.rs:14 crate::Reply::load": "confirmed",
		}},

		{"versions of one function for different platforms", map[string]string{
			"Cargo.toml": "[package]\nname = \"app\"\n",
			"src/main.rs": `#[cfg(unix)]
fn home() {}
#[cfg(windows)]
fn home() {}
fn main() { home(); }
`,
		}, map[string]string{"src/main.rs:5 crate::home": "probable"}},
	})
}
