import service from '@/utils/request'

export const getRS232RelayStatus = () => {
  return service({
    url: '/rs232/relay/status',
    method: 'get',
    donNotShowLoading: true
  })
}

export const startRS232Relay = (data) => {
  return service({
    url: '/rs232/relay/start',
    method: 'post',
    data
  })
}

export const stopRS232Relay = () => {
  return service({
    url: '/rs232/relay/stop',
    method: 'post'
  })
}

export const saveRS232DirectUpgradeBin = (file, options = {}) => {
  const data = new FormData()
  data.append('file', file)
  if (options.address !== undefined && options.address !== null) {
    data.append('address', String(options.address))
  }
  return service({
    url: '/rs232/upgrade/bin',
    method: 'post',
    data,
    headers: {
      'Content-Type': 'multipart/form-data'
    }
  })
}

export const startRS232DirectUpgrade = saveRS232DirectUpgradeBin

export const cancelRS232DirectUpgrade = () => {
  return service({
    url: '/rs232/upgrade/cancel',
    method: 'post'
  })
}
