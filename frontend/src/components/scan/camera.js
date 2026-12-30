// 等待视频首帧：监听必须在设置 video.srcObject 之前注册，避免事件竞态。
// 不依赖单一事件（移动端省流量时 loadeddata 可能不触发），以 readyState + videoWidth 为准。
export function waitForFrame(video, timeoutMs = 5000) {
  if (video.readyState >= 2 && video.videoWidth > 0) return Promise.resolve()
  return new Promise((resolve, reject) => {
    let timer = null
    const cleanup = () => {
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
      video.removeEventListener('loadeddata', onReady)
      video.removeEventListener('canplay', onReady)
      video.removeEventListener('playing', onReady)
      video.removeEventListener('error', onError)
    }
    const onReady = () => {
      if (video.readyState >= 2 && video.videoWidth > 0) {
        cleanup()
        resolve()
      }
    }
    const onError = () => {
      cleanup()
      reject(new Error('video error'))
    }
    timer = setTimeout(() => {
      cleanup()
      reject(new Error('video timeout'))
    }, timeoutMs)
    video.addEventListener('loadeddata', onReady)
    video.addEventListener('canplay', onReady)
    video.addEventListener('playing', onReady)
    video.addEventListener('error', onError)
  })
}
