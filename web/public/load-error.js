// Shows the message of index.html when the app cannot start. A file of its own, because the CSP blocks inline scripts and
// the app's modules may be what failed. The app removes the message when it renders.
// Safari reports a module that fails in its top-level await only as an unhandled rejection.
for (const event of ['error', 'unhandledrejection'])
  addEventListener(event, ({ target }) => {
    // The app can still start without a preload or a stylesheet.
    if (!(target instanceof HTMLLinkElement)) document.getElementById('load-error')?.removeAttribute('hidden')
  }, true)
