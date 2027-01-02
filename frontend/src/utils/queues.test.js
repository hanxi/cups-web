import test from 'node:test'
import assert from 'node:assert/strict'
import { bindingOwner, connection, parseSnapshot, snapshot, usbBase, usbPort } from './queues.js'

const base = 'usb://TSC%20Inc./TTP?serial=001'
const a = base + '&port=1-1.3'
const b = base + '&port=1-4.2'
const q = { name: 'A', device: a, port: '1-1.3', info: 'Label', location: '', default: false, makeAndModel: 'Raw' }

test('USB discovery preserves identity and distinguishes uncertainty from absence', () => {
  assert.equal(usbBase(a), base)
  assert.equal(usbPort(a), '1-1.3')
  assert.equal(connection(q, null), 'unknown')
  assert.equal(connection(q, [base]), 'unknown')
  assert.equal(connection(q, [a,b]), 'online')
  assert.equal(connection(q, [b]), 'missing')
  assert.equal(connection({ device: base }, [a,b]), 'ambiguous')
  assert.equal(bindingOwner(a, [q]), q)
  assert.equal(bindingOwner(b, [q]), undefined)
  assert.equal(bindingOwner(b, [{ name: 'B', device: base }]).name, 'B')
})

test('snapshot import validates names, deduplicates and strips unrelated properties', () => {
  const read = queues => parseSnapshot(JSON.stringify({ version: 1, queues }))
  assert.deepEqual(read([{ ...q, jobs: 2, model: 'raw' }]), snapshot([q]).queues)
  assert.throws(() => read([q, { ...q, name: 'a' }]))
  assert.throws(() => read([{ ...q, name: '../bad' }]))
  assert.throws(() => read([{ ...q, device: 'ipp://user:pass@host' }]))
  assert.throws(() => read([{ ...q, device: 'file:///output' }]))
})
