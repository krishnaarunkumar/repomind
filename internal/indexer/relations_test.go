package indexer_test

import (
	"context"
	"strings"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/resolver"
)

// relationsOf lists the edges between types as "child kind parent confidence".
func relationsOf(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	_, _, _, edges := indexFiles(t, files)
	got := make(map[string]string)
	for _, e := range edges {
		if e.Kind == domain.RelationInherits || e.Kind == domain.RelationImplements {
			short := func(qn string) string { return qn[strings.LastIndexAny(qn, "./:")+1:] }
			got[short(e.SrcQN)+" "+string(e.Kind)+" "+short(e.DstQN)] = string(e.Confidence)
		}
	}
	return got
}

func TestInheritance(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files map[string]string
		want  map[string]string
	}{
		{"go", map[string]string{
			"go.mod":     "module ex.com/r\n\ngo 1.22\n",
			"api/api.go": "package api\n\nimport \"context\"\n\ntype Order struct{}\n\ntype Store interface {\n\tPut(ctx context.Context, o *Order) error\n}\n\ntype Named interface{ Name() string }\n\ntype hidden interface{ secret() }\n",
			"db/db.go":   "package db\n\nimport (\n\t\"context\"\n\t\"ex.com/r/api\"\n)\n\ntype base struct{}\n\nfunc (base) Name() string { return \"\" }\n\ntype Disk struct{ base }\n\nfunc (d *Disk) Put(c context.Context, order *api.Order) error { return nil }\n\ntype Wrong struct{}\n\nfunc (Wrong) Put(o *api.Order) error { return nil }\nfunc (Wrong) secret() {}\n",
			// Knows neither of the two others.
			"mem/mem.go": "package mem\n\nimport \"context\"\n\ntype Named2 interface{ Name() string }\n\ntype Memory struct{ gone.Thing }\n\nfunc (Memory) Name() string { return \"\" }\n\nvar _ context.Context\n",
		}, map[string]string{
			"Disk implements Store": "confirmed", "Disk implements Named": "confirmed", "Disk implements Named2": "confirmed", "Disk inherits base": "confirmed",
			"base implements Named": "confirmed", "base implements Named2": "confirmed", "Memory implements Named": "probable", "Memory implements Named2": "probable",
		}},
		{"python", map[string]string{
			"base.py": "class Base: pass\n",
			"app.py":  "from base import Base\nimport lib\nclass Child(Base): pass\nclass Other(lib.Thing): pass\n",
		}, map[string]string{"Child inherits Base": "confirmed"}},
		{"typescript", map[string]string{
			"base.ts": "export interface Shape { area(): number }\nexport interface Solid extends Shape {}\nexport class Base {}\n",
			"app.ts":  "import { Base, Shape, Solid as S } from './base';\nexport class Box extends Base implements Shape, S { area() { return 1 } }\n",
		}, map[string]string{"Solid inherits Shape": "confirmed", "Box inherits Base": "confirmed", "Box implements Shape": "confirmed", "Box implements Solid": "confirmed"}},
		{"java", map[string]string{
			"a/Store.java": "package a;\npublic interface Store {}\n", "a/Base.java": "package a;\npublic class Base {}\n",
			"b/Disk.java": "package b;\nimport a.*;\nclass Disk extends Base implements Store, Runnable { public void run() {} }\n",
		}, map[string]string{"Disk inherits Base": "confirmed", "Disk implements Store": "confirmed"}},
		{"c++", map[string]string{
			"base.hpp": "#pragma once\nclass Base { public: virtual ~Base() {} };\n",
			"app.cpp":  "#include \"base.hpp\"\nclass Child : public Base {};\n",
		}, map[string]string{"Child inherits Base": "confirmed"}},
		{"rust", map[string]string{
			"Cargo.toml": "[package]\nname = \"app\"\n",
			"src/lib.rs": "pub trait Named {}\npub trait Store: Named {}\npub struct Disk;\nimpl Store for Disk {}\nimpl Clone for Disk { fn clone(&self) -> Self { Disk } }\n",
		}, map[string]string{"Store inherits Named": "confirmed", "Disk implements Store": "confirmed"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := relationsOf(t, tt.files)
			for key, want := range tt.want {
				if got[key] != want {
					t.Errorf("%s: got %q, want %q", key, got[key], want)
				}
			}
			for key, confidence := range got {
				if tt.want[key] == "" {
					t.Errorf("unexpected: %s %s", key, confidence)
				}
			}
		})
	}
}

func TestGoAcrossFiles(t *testing.T) {
	const gomod = "module ex.com/c\n\ngo 1.22\n"
	runResolutionCases(t, []resolutionCase{
		{"types from other files, packages and tests", map[string]string{
			"go.mod":         gomod,
			"db/types.go":    "package db\n\ntype DB struct{ log *Log }\n\ntype Log struct{}\n",
			"db/methods.go":  "package db\n\nfunc Open() *DB { return &DB{} }\n\nfunc (d *DB) Find() *Row { d.log.Print(); return nil }\n\nfunc (l *Log) Print() {}\n\ntype Row struct{}\n\nfunc (r *Row) Scan() {}\n",
			"db/db_test.go":  "package db\n\nfunc helper() *DB { return Open() }\n",
			"db/ext_test.go": "package db_test\n\nimport \"ex.com/c/db\"\n\nfunc check() { db.Open().Find().Scan() }\n",
			"app/app.go":     "package app\n\nimport \"ex.com/c/db\"\n\nfunc Run() {\n\td := db.Open()\n\td.Find().Scan()\n}\n",
			"other/gone.go":  "package other\n\nimport \"example.com/missing\"\n\ntype T struct{ missing.Base }\n\ntype U struct{ T; V }\n\ntype V struct{}\n\nfunc (V) Go() {}\n\nfunc near(u U) { u.Go() }\n\ntype W struct{ V }\n\ntype X struct{ T; W }\n\nfunc far(x X) { x.Go() }\n",
		}, map[string]string{
			"db/methods.go:5 ex.com/c/db.Log.Print": "confirmed", "db/db_test.go:3 ex.com/c/db.Open": "confirmed",
			"db/ext_test.go:5 ex.com/c/db.Open": "confirmed", "db/ext_test.go:5 ex.com/c/db.DB.Find": "confirmed", "db/ext_test.go:5 ex.com/c/db.Row.Scan": "confirmed",
			"app/app.go:6 ex.com/c/db.Open": "confirmed", "app/app.go:7 ex.com/c/db.DB.Find": "confirmed", "app/app.go:7 ex.com/c/db.Row.Scan": "confirmed",
			// In the second call the unknown type could have the method at the same depth.
			"other/gone.go:13 ex.com/c/other.V.Go": "confirmed", "other/gone.go:19 ex.com/c/other.V.Go": "probable",
		}},
		{"one function for each system", map[string]string{
			"go.mod":       gomod,
			"a.go":         "package c\n\nfunc run() { home() }\n",
			"a_linux.go":   "package c\n\nfunc home() {}\n",
			"a_windows.go": "package c\n\nfunc home() { only() }\n\nfunc only() {}\n",
		}, map[string]string{"a.go:3 ex.com/c.home": "probable", "a_windows.go:3 ex.com/c.only": "confirmed"}},
	})
}

func TestResolverStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolver.New().Resolve(ctx, resolver.Input{}); err == nil {
		t.Fatal("a cancelled run gave a result")
	}
}
