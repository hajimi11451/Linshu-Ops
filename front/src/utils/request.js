import axios from 'axios'
import { ElMessage } from 'element-plus'
import router from '../router'

const request = axios.create({
  baseURL: '/',
  timeout: 15000,
  withCredentials: true,
})

request.interceptors.response.use(
  response => {
    const res = response.data
    if (res && typeof res === 'object' && 'code' in res) {
      if (res.code !== 200) {
        const error = new Error(res.msg || '请求失败')
        error.code = res.code
        return Promise.reject(error)
      }
      return res.data !== undefined ? res.data : res
    }
    return res
  },
  error => {
    if (error.response && error.response.status === 401) {
      localStorage.removeItem('user')
      const current = router.currentRoute?.value?.path || ''
      if (current !== '/login' && current !== '/register') {
        ElMessage.warning('登录已过期，请重新登录')
        router.push('/login')
      }
      const msg = error.response?.data?.msg || '未授权，请重新登录'
      return Promise.reject(new Error(msg))
    }

    if (error.response && error.response.data) {
      const res = error.response.data
      if (res && typeof res === 'object' && 'msg' in res) {
        const err = new Error(res.msg || '请求失败')
        err.code = res.code || error.response.status
        return Promise.reject(err)
      }
    }
    if (error.request && !error.response) {
      const err = new Error('无法连接后端服务，请确认服务已启动')
      err.code = 'NETWORK_ERROR'
      return Promise.reject(err)
    }
    return Promise.reject(error)
  }
)

export default request
