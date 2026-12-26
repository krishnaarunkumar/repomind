package indexer_test

import (
	"context"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/store/postgres"
)

func TestJavaScriptCallResolution(t *testing.T) {
	runResolutionCases(t, []resolutionCase{
		{"imports, renames and re-exports", map[string]string{
			"src/math.ts":  "export function add(a: number) { return a }\nexport const twice = (a: number) => add(a)\nfunction hidden() {}\nexport { hidden as shown }\nexport default function () {}\n",
			"src/index.ts": "export * from './math'\nexport { add as plus } from './math'\n",
			"app.ts": `import main, { add, twice as double, shown } from './src/math'
import * as all from './src'
import { plus } from './src/index.js'
import { readFile } from 'node:fs'
add(1)
double(2)
shown()
main()
all.twice(3)
plus(4)
readFile()
all.missing()
`,
		}, map[string]string{
			"src/math.ts:2 src/math.add": "confirmed", "app.ts:5 src/math.add": "confirmed", "app.ts:6 src/math.twice": "confirmed",
			"app.ts:7 src/math.hidden": "confirmed", "app.ts:8 src/math.default": "confirmed", "app.ts:9 src/math.twice": "confirmed",
			"app.ts:10 src/math.add": "confirmed",
		}},

		{"CommonJS", map[string]string{
			"lib/tools.js": "exports.one = function () {}\nfunction two() {}\nmodule.exports.two = two\n",
			"lib/pack.js":  "const three = () => {}\nmodule.exports = { three, four() {}, five: three }\n",
			"lib/fn.js":    "module.exports = function run() {}\n",
			"app.js": `const tools = require('./lib/tools')
const { three, four: quatre } = require('./lib/pack')
const run = require('./lib/fn')
tools.one()
tools.two()
three()
quatre()
run()
require('./lib/pack').five()
`,
		}, map[string]string{
			"app.js:4 lib/tools.one": "confirmed", "app.js:5 lib/tools.two": "confirmed", "app.js:6 lib/pack.three": "confirmed",
			"app.js:7 lib/pack.four": "confirmed", "app.js:8 lib/fn.run": "confirmed", "app.js:9 lib/pack.three": "confirmed",
		}},

		{"shadowing and reassignment", map[string]string{"a.ts": `function go() {}
let change = () => 1
change = () => 2
export function f(go: () => void) { go(); change() }
export function g() { const go = JSON.parse('1'); go() }
export function h() { go(); { function go() {} go() } }
`}, map[string]string{"a.ts:6 a.go": "confirmed", "a.ts:6 a.h.go": "confirmed"}},

		{"methods by declared type and construction", map[string]string{
			"svc.ts": "export class Svc { save() {} load() {} }\nexport const shared = new Svc()\nexport interface Store { put(): void }\n",
			"app.ts": `import { Svc, shared, type Store } from './svc'
class App {
  constructor(private svc: Svc, private store: Store, private any1: any) {}
  own = new Svc()
  run(other: Svc | undefined) {
    this.svc.save()
    this.own.save()
    other?.load()
    this.store.put()
    this.any1.save()
    const made = new Svc()
    made.load()
    shared.save()
    let free = JSON.parse('')
    free.load()
  }
}
`}, map[string]string{
			"app.ts:4 svc.Svc": "confirmed", "app.ts:6 svc.Svc.save": "confirmed", "app.ts:7 svc.Svc.save": "confirmed", "app.ts:8 svc.Svc.load": "confirmed",
			"app.ts:10 svc.Svc.save": "probable", "app.ts:11 svc.Svc": "confirmed", "app.ts:12 svc.Svc.load": "confirmed", "app.ts:13 svc.Svc.save": "confirmed",
			"app.ts:15 svc.Svc.load": "probable", "svc.ts:2 svc.Svc": "confirmed",
		}},

		{"inheritance", map[string]string{
			"base.ts": "export class Base { constructor() {} step() {} once() {} static make() {} static both() {} both() {} }\n",
			"app.ts": `import { Base } from './base'
import { Component } from 'react'
class Child extends Base {
  constructor() { super(); this.step(); this.once() }
  step() { super.step() }
}
class Leaf extends Child {}
function use(b: Base, c: Child) { b.step(); c.step(); c.once(); new Leaf(); Child.make(); Base.both(); b.both() }
class View extends Component { go() { this.setState(); this.go() } }
`}, map[string]string{
			"app.ts:4 base.Base.constructor": "confirmed", "app.ts:4 app.Child.step": "confirmed", "app.ts:4 base.Base.once": "confirmed",
			"app.ts:5 base.Base.step": "confirmed", "app.ts:8 base.Base.step": "probable", "app.ts:8 app.Child.step": "confirmed",
			"app.ts:8 base.Base.once": "confirmed", "app.ts:8 app.Leaf": "confirmed", "app.ts:8 app.Child.constructor": "confirmed",
			"app.ts:8 base.Base.make": "confirmed", "app.ts:9 app.View.go": "confirmed", "app.ts:8 base.Base.both": "probable",
		}},

		{"objects, components and wrappers", map[string]string{
			"api.ts":     "const inner = { deep() {} }\nexport const api = { get: () => 1, inner, more: { put() {} } }\n",
			"button.tsx": "import { memo } from 'react'\nexport const Button = memo(function Button() { return <b/> })\nexport default Button\n",
			"app.tsx": `import { api } from './api'
import Btn, { Button } from './button'
export function App() {
  api.get()
  api.more.put()
  const load = useCallback(() => api.get(), [])
  load()
  return <div onClick={load}><Button/><Btn>x</Btn></div>
}
`}, map[string]string{
			"app.tsx:4 api.api.get": "confirmed", "app.tsx:5 api.api.more.put": "confirmed", "app.tsx:6 api.api.get": "confirmed",
			"app.tsx:7 app.App.load": "confirmed", "app.tsx:8 button.Button": "confirmed",
		}},

		{"members added after the declaration", map[string]string{"a.js": `const app = {}
app.use = function use() { this.lazy() }
app.lazy = function () {}
app.lazy = function () {}
function Old() {}
Old.prototype.run = function () {}
app.use()
app.lazy()
`}, map[string]string{"a.js:7 a.app.use": "confirmed"}},

		{"aliases from tsconfig, workspaces and duplicates", map[string]string{
			"web/tsconfig.json":      "{\n  // The usual setup.\n  \"extends\": \"./tsconfig.base\",\n  \"compilerOptions\": { \"strict\": true, },\n}\n",
			"web/tsconfig.base.json": `{"compilerOptions": {"paths": {"@/*": ["./src/*"]}}}`,
			"web/src/lib/x.ts":       "export function x() {}\n",
			"web/src/app.ts":         "import { x } from '@/lib/x'\nimport { y } from '@acme/tool'\nimport { z } from '@/gone'\nx()\ny()\nz()\n",
			"tool/package.json":      `{"name": "@acme/tool"}`,
			"tool/src/index.ts":      "export function y() {}\n",
			"other/app.ts":           "import { x } from '@/lib/x'\nx()\n",
			"web/src/lib/x.test.js":  "import { x } from './x'\nx()\n",
		}, map[string]string{
			"web/src/app.ts:4 web/src/lib/x.x": "confirmed", "web/src/app.ts:5 tool/src/index.y": "probable",
			"web/src/lib/x.test.js:2 web/src/lib/x.x": "confirmed",
		}},

		{"two star exports of one name", map[string]string{
			"a.ts": "export function f() {}\n", "b.ts": "export function f() {}\n",
			"all.ts": "export * from './a'\nexport * from './b'\n", "app.ts": "import { f } from './all'\nf()\n",
		}, map[string]string{"app.ts:2 a.f": "probable"}},
	})
}

func TestJavaScriptSyntaxErrorIsReported(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "ok.ts", "export function a() {}\n")
	writeFile(t, dir, "bad.ts", "function ( {\n")
	writeFile(t, dir, "later.ts", "export function b() {}\n")
	store, svc := newHarness(t)
	repo, err := store.CreateRepo(context.Background(), postgres.DefaultWorkspace, domain.ProviderLocal, dir, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if summary := index(t, store, svc, &repo, domain.IndexFull); summary.FilesFailed != 1 || summary.Counts.Symbols != 2 || summary.Counts.Diagnostics != 1 {
		t.Fatalf("one broken file must not hide the others: %+v", summary)
	}
}
