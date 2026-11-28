import request from '../utils/request'

export function getOpsStatus() {
  return request({
    url: '/api/ops/status',
    method: 'get',
  })
}

export function stopOpenCodeEngine() {
  return request({
    url: '/api/ops/opencode/stop',
    method: 'post',
  })
}

export function listOpsSessions(serverIp) {
  return request({
    url: '/api/ops/sessions',
    method: 'get',
    params: { serverIp },
  })
}

export function createOpsSession(data) {
  return request({
    url: '/api/ops/sessions',
    method: 'post',
    data,
  })
}

export function getOpsSessionMessages(sessionId) {
  return request({
    url: `/api/ops/sessions/${sessionId}/messages`,
    method: 'get',
  })
}

export function updateOpsSessionSettings(sessionId, data) {
  return request({
    url: `/api/ops/sessions/${sessionId}/settings`,
    method: 'post',
    data,
  })
}

export function deleteOpsSession(sessionId) {
  return request({
    url: `/api/ops/sessions/${sessionId}`,
    method: 'delete',
  })
}

export function listOpsNotes(serverIp) {
  return request({
    url: '/api/ops/notes',
    method: 'get',
    params: { serverIp },
  })
}

export function readOpsNote(serverIp, name) {
  return request({
    url: '/api/ops/notes',
    method: 'get',
    params: { serverIp, name },
  })
}

export function saveOpsNote(data) {
  return request({
    url: '/api/ops/notes',
    method: 'post',
    data,
  })
}
