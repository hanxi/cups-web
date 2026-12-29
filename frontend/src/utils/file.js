// ODF and OOXML share the modern browser component. Binary Office support
// can be switched off independently, including in Web Lite.
const modernOffice = {
  docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  xlsx: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  pptx: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  odt: 'application/vnd.oasis.opendocument.text',
  ods: 'application/vnd.oasis.opendocument.spreadsheet',
  odp: 'application/vnd.oasis.opendocument.presentation',
}
const legacyOffice = { doc: 'application/msword', xls: 'application/vnd.ms-excel', ppt: 'application/vnd.ms-powerpoint' }
const officeTypes = new Map([...Object.entries(modernOffice), ...Object.entries(legacyOffice)].map(([ext, mime]) => [mime, ext]))

export function officeExtensions(includeLegacy) {
  const formats = Object.keys(modernOffice)
  if (includeLegacy) formats.push(...Object.keys(legacyOffice))
  return formats.map(ext => '.' + ext).join(',')
}

export function browserOfficeFormat(file, includeLegacy = false, includeModern = true) {
  let ext = /\.([^.]+)$/.exec(file.name)?.[1].toLowerCase()
  if (!Object.hasOwn(modernOffice, ext) && !Object.hasOwn(legacyOffice, ext)) ext = officeTypes.get(file.type)
  if (includeLegacy && Object.hasOwn(legacyOffice, ext)) return ext
  return includeModern && Object.hasOwn(modernOffice, ext) ? ext : ''
}

export function isOfficeFile(file) {
  return !!browserOfficeFormat(file, true)
}

export function isOFDFile(f) {
  return /\.ofd$/i.test(f.name)
}
