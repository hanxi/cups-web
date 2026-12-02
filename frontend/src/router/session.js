export async function navigateAfterSessionLoad(router, session) {
  // 首次加载时，/api/session 可能比 hash 路由先就绪。
  await router.isReady()
  const { name, query } = router.currentRoute.value
  if (name === 'login') {
    const explicitLogin = query.local === '1' || Boolean(query.oidc_error)
    if (!session || (session.username === 'guest' && explicitLogin)) return
  }
  await router.push(session ? '/print' : '/login')
}
