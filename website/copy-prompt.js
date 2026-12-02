for (const panel of document.querySelectorAll('.install-prompt')) {
  const button = panel.querySelector('[data-copy-prompt]')
  const prompt = panel.querySelector('[data-prompt]')
  const status = panel.querySelector('[role="status"]')

  button.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(prompt.textContent)
      status.textContent = status.dataset.copied
    } catch {
      const selection = window.getSelection()
      if (selection) {
        const range = document.createRange()
        range.selectNodeContents(prompt)
        selection.removeAllRanges()
        selection.addRange(range)
      }
      status.textContent = status.dataset.copyFailed
    }
  })

  button.hidden = false
}
