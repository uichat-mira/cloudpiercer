// Run beside the pinned DC core and extracted edit.ts highlightDifferences.
// Only the upstream pure functions are invoked. See fuzzy.md.
import {runFuzzySearch, getSimilarityRatio} from './core.mts'
import {highlightDifferences} from './diff.mts'

const cases = [
  ['threshold', 'abcdefgXYZ', 'abcdefghij'],
  ['below', 'abcdefWXYZ', 'abcdefghij'],
  ['rounded', 'a'.repeat(16) + 'x'.repeat(7), 'a'.repeat(23)],
  ['non-BMP', '🙂ABCD', '🙂ABXD'],
  ['combining', 'e\u0301clair', 'éclair'],
  ['two-candidates', 'foo1|foo2', 'foo3'],
  ['trim', '01234hello world9876', 'hello wurld'],
  ['CRLF', 'hello\r\nword', 'hello\nworld']
]
console.log(JSON.stringify(cases.map(([name, text, query]) => {
  const {value, distance} = runFuzzySearch(text, query).result
  const similarity = getSimilarityRatio(query, value)
  const diff = similarity >= 0.7 ? highlightDifferences(query, value) : null
  return {name, text, query, value, distance, similarity, diff}
}), null, 2))
