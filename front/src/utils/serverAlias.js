export function normalizeAlias(alias) {
  return String(alias || '').trim()
}

export function formatServerLabel(serverIp, alias) {
  const ip = String(serverIp || '').trim()
  const name = normalizeAlias(alias)
  if (!name) return ip || '-'
  if (!ip) return name
  return `${name} (${ip})`
}

export function resolveAliasFromMap(aliasMap, serverIp, fallbackAlias = '') {
  const direct = normalizeAlias(fallbackAlias)
  if (direct) return direct
  if (!aliasMap || !serverIp) return ''
  return normalizeAlias(aliasMap[String(serverIp).trim()])
}
