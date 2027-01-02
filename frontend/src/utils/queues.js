export function usbPort(uri) {
  return uri.startsWith('usb://') && uri.includes('?serial=')
    ? uri.match(/&port=(\d+-\d+(?:\.\d+){0,6})$/)?.[1] || ''
    : ''
}

export function usbBase(uri) {
  const port = usbPort(uri)
  return port ? uri.slice(0, -port.length - 6) : uri
}

export function connection(queue, devices) {
  if (!queue.device.startsWith('usb://') || !devices) return 'unknown'
  if (queue.port && devices.some(d => !usbPort(d) && d === usbBase(queue.device))) return 'unknown'
  const matches = devices.filter(d => queue.port ? d === queue.device : usbBase(d) === queue.device)
  if (matches.length > 1) return 'ambiguous'
  return matches.length ? 'online' : 'missing'
}

export function bindingOwner(device, queues, except) {
  return queues.find(q => q.name !== except && (
    (q.port && q.port === usbPort(device)) || (!q.port && q.device === usbBase(device))
  ))
}

export function snapshot(queues) {
  return { version: 1, queues: queues.map(({name, info, location, shared, device, makeAndModel, default: isDefault}) =>
    ({ name, info, location, shared, device, makeAndModel, default: isDefault })) }
}

const queueName = /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,126}$/

export function parseSnapshot(text) {
  const data = JSON.parse(text)
  const names = new Set()
  if (data?.version !== 1 || !Array.isArray(data.queues) || !data.queues.length) throw Error()
  for (const q of data.queues) {
    if (!q || typeof q.name !== 'string' || !queueName.test(q.name)
      || names.has(q.name.toLowerCase()) || ['info','location','device','makeAndModel'].some(k => typeof q[k] !== 'string')
      || (q.shared !== undefined && typeof q.shared !== 'boolean') || typeof q.default !== 'boolean'
      || (q.device && (!/^(usb|ipps?|socket|lpd):\/\//.test(q.device) || q.device.includes('@')))) throw Error()
    names.add(q.name.toLowerCase())
  }
  // Drop unexpected fields before constructing any mutation.
  return snapshot(data.queues).queues
}

export function bindingOptions(queue, queues, devices, allowSwap) {
  const base = usbBase(queue.device)
  const canSwap = allowSwap && queueName.test(queue.name) && queue.port && connection(queue, devices) === 'online' &&
    !bindingOwner(queue.device, queues, queue.name)
  return [...new Set(devices)].filter(d => usbPort(d) && usbBase(d) === base && d !== queue.device).map(device => {
    const owner = bindingOwner(device, queues, queue.name)
    const swap = !!(canSwap && owner?.device === device && queueName.test(owner.name) &&
      owner.name.toLowerCase() !== queue.name.toLowerCase() && connection(owner, devices) === 'online' &&
      !bindingOwner(device, queues, owner.name))
    return { device, owner, swap }
  })
}
