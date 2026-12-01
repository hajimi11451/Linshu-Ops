import request from '../utils/request'

export function getAISettings() {
  return request({
    url: '/api/settings/ai',
    method: 'get',
  })
}

export function saveAIProvider(data) {
  return request({
    url: '/api/settings/ai/providers',
    method: 'post',
    data,
  })
}

export function activateAIProvider(id, role = 'all') {
  return request({
    url: `/api/settings/ai/providers/${id}/activate`,
    method: 'post',
    data: { role },
  })
}

export function deleteAIProvider(id) {
  return request({
    url: `/api/settings/ai/providers/${id}`,
    method: 'delete',
  })
}

export function testAIProvider(data) {
  return request({
    url: '/api/settings/ai/test',
    method: 'post',
    timeout: 30000,
    data,
  })
}

export function fetchAIModels(data) {
  return request({
    url: '/api/settings/ai/models',
    method: 'post',
    timeout: 20000,
    data,
  })
}
