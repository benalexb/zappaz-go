// Chrome 158 leaves a media demux that cannot open in a pending state. Headless
// virtual time never elapses while that load is outstanding, so --dump-dom
// does not return. These fixtures replace playback themselves and only need
// the src value to stay visible to script.
export const isolatedMediaSrcScript = `<script>(() => {
  const values = new WeakMap()
  const attribute = Element.prototype
  const getAttribute = attribute.getAttribute
  const setAttribute = attribute.setAttribute
  const removeAttribute = attribute.removeAttribute
  const hasAttribute = attribute.hasAttribute
  const mediaSrc = (node, name) => name === 'src' && node instanceof HTMLMediaElement
  attribute.getAttribute = function (name) {
    if (mediaSrc(this, name)) return values.has(this) ? values.get(this) : null
    return getAttribute.call(this, name)
  }
  attribute.setAttribute = function (name, value) {
    if (mediaSrc(this, name)) {
      values.set(this, String(value))
      return
    }
    return setAttribute.call(this, name, value)
  }
  attribute.removeAttribute = function (name) {
    if (mediaSrc(this, name)) {
      values.delete(this)
      return
    }
    return removeAttribute.call(this, name)
  }
  attribute.hasAttribute = function (name) {
    if (mediaSrc(this, name)) return values.has(this)
    return hasAttribute.call(this, name)
  }
  Object.defineProperty(HTMLMediaElement.prototype, 'src', {
    configurable: true,
    enumerable: true,
    get() {
      return values.get(this) ?? ''
    },
    set(value) {
      if (value == null || value === '') values.delete(this)
      else values.set(this, String(value))
    },
  })
})()</script>`

// A video pointed at an image blob makes Chrome 158 kill the renderer while
// DevTools is attached. Report the load as a failed media element instead.
export const isolatedVideoSrcScript = `<script>(() => {
  const values = new WeakMap()
  const failed = new WeakSet()
  const attribute = Element.prototype
  const getAttribute = attribute.getAttribute
  const setAttribute = attribute.setAttribute
  const removeAttribute = attribute.removeAttribute
  const hasAttribute = attribute.hasAttribute
  const videoSrc = (node, name) => name === 'src' && node instanceof HTMLVideoElement
  const fail = (element) => {
    if (failed.has(element)) return
    failed.add(element)
    queueMicrotask(() => element.dispatchEvent(new Event('error')))
  }
  attribute.getAttribute = function (name) {
    if (videoSrc(this, name)) return values.has(this) ? values.get(this) : null
    return getAttribute.call(this, name)
  }
  attribute.setAttribute = function (name, value) {
    if (videoSrc(this, name)) {
      values.set(this, String(value))
      fail(this)
      return
    }
    return setAttribute.call(this, name, value)
  }
  attribute.removeAttribute = function (name) {
    if (videoSrc(this, name)) {
      values.delete(this)
      failed.delete(this)
      return
    }
    return removeAttribute.call(this, name)
  }
  attribute.hasAttribute = function (name) {
    if (videoSrc(this, name)) return values.has(this)
    return hasAttribute.call(this, name)
  }
  Object.defineProperty(HTMLVideoElement.prototype, 'src', {
    configurable: true,
    enumerable: true,
    get() {
      return values.get(this) ?? ''
    },
    set(value) {
      if (value == null || value === '') {
        values.delete(this)
        failed.delete(this)
        return
      }
      values.set(this, String(value))
      fail(this)
    },
  })
})()</script>`
