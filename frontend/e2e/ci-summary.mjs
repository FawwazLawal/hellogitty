// Judges a full run of the browser tests and prints how many ran, failed and
// were skipped. The run passes only when both lists below match it exactly.
//   node e2e/ci-summary.mjs test-results/ci.json
import { readFileSync } from 'node:fs'

// Tests that may be skipped, and why. A skipped test proves nothing.
const skips = {
  'desktop-1400 | alerts.spec.ts | no horizontal overflow at 390px on any alert page': 'runs under mobile-390',
  'desktop-1400 | feed.spec.ts | no horizontal overflow at 390px': 'runs under mobile-390',
  'desktop-1400 | help.spec.ts | no horizontal overflow at 390px': 'runs under mobile-390',
}

// Tests that fail because of a known fault in the app, and its issue. Whoever
// fixes one deletes its line: a listed test that passes fails the run.
const known = {
  'desktop-1400 | app.spec.ts | vermilion/dark: no serious or critical axe violations': '#406',
  'desktop-1400 | app.spec.ts | vermilion/light: no serious or critical axe violations': '#406',
  'desktop-1400 | app.spec.ts | azure/dark: no serious or critical axe violations': '#406',
  'desktop-1400 | app.spec.ts | azure/light: no serious or critical axe violations': '#406',
  'desktop-1400 | app.spec.ts | bone/dark: no serious or critical axe violations': '#406',
  'desktop-1400 | app.spec.ts | bone/light: no serious or critical axe violations': '#406',
  'desktop-1400 | conversations.spec.ts | passes axe on serious/critical': '#407',
  'desktop-1400 | issues.spec.ts | no serious or critical axe violations': '#407',
  'desktop-1400 | repos.spec.ts | no serious or critical axe violations': '#407',
  'desktop-1400 | your-repos.spec.ts | axe reports no serious or critical violations': '#407',
  'desktop-1400 | budget.spec.ts | the app shell stays within its measured baseline': '#408',
}

const report = JSON.parse(readFileSync(process.argv[2], 'utf8'))
const count = { passed: 0, failed: 0, known: 0, skipped: 0 }
const seen = new Set()
const wrong = []

function walk(suite) {
  for (const spec of suite.specs ?? []) {
    for (const test of spec.tests) {
      const id = `${test.projectName} | ${spec.file} | ${spec.title}`
      if (test.status === 'expected') count.passed++
      else if (test.status === 'skipped') {
        count.skipped++
        if (id in skips) seen.add(id)
        else wrong.push(`skipped, and not on the list: ${id}`)
      } else if (id in known) {
        count.known++
        seen.add(id)
      } else {
        count.failed++
        wrong.push(`failed: ${id}`)
      }
    }
  }
  for (const s of suite.suites ?? []) walk(s)
}
for (const s of report.suites) walk(s)
for (const e of report.errors ?? []) wrong.push(`error: ${e.message}`)
for (const id of Object.keys(skips)) if (!seen.has(id)) wrong.push(`on the skip list, but not skipped: ${id}`)
for (const [id, issue] of Object.entries(known)) if (!seen.has(id)) wrong.push(`on the known list (${issue}), but it doesn't fail: ${id}`)
if (count.passed === 0) wrong.push('no test passed')

console.log(`browser tests: ${count.passed} passed, ${count.failed} failed, ${count.known} failed as known, ${count.skipped} skipped`)
for (const w of wrong) console.log(`  ${w}`)
process.exit(wrong.length ? 1 : 0)
