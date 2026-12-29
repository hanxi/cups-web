import { test } from 'node:test'
import assert from 'node:assert/strict'
import { browserOfficeFormat, isOfficeFile, officeExtensions } from './file.js'

test('OpenDocument uses the modern component in Web and Lite, independent of binary Office', () => {
  for (const [format, mime] of [['odt', 'text'], ['ods', 'spreadsheet'], ['odp', 'presentation']]) {
    const file = { name: 'draft.' + format.toUpperCase(), type: 'image/jpeg' }
    assert.ok(isOfficeFile(file))
    assert.equal(browserOfficeFormat(file, false), format)
    assert.equal(browserOfficeFormat(file, true, false), '')
    assert.equal(browserOfficeFormat({ name: 'file', type: 'application/vnd.oasis.opendocument.' + mime }), format)
    assert.ok(officeExtensions(false).split(',').includes('.' + format))
  }
  assert.equal(browserOfficeFormat({ name: 'file.doc' }), '')
  assert.equal(browserOfficeFormat({ name: 'file.doc' }, true, false), 'doc')
  for (const name of ['file.odf', 'file.ofd', 'file.ods.exe', 'file.constructor', 'file.__proto__']) {
    assert.equal(browserOfficeFormat({ name }, true), '')
  }
})
