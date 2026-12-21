(() => {
  const definitions = []
  const tools = new Map()
  const commands = new Map()

  function register(def, isCommand) {
    if (typeof def.handler !== 'function') throw new TypeError('handler must be a function')
    const path = isCommand ? def.path : undefined
    if (isCommand && (!Array.isArray(path) || !path.length)) throw new TypeError('expected command path')
    const name = isCommand ? path.join(' ').toLowerCase() : def.name
    const handlers = isCommand ? commands : tools
    if (handlers.has(name)) throw new Error('Duplicate registration: ' + name)
    handlers.set(name, def.handler)
    definitions.push({name, path, description: def.description || '', inputSchema: def.inputSchema || {type: 'object'}})
  }

  globalThis.oneach = Object.freeze({
    registerTool: def => register(def, false),
    registerCommand: def => register(def, true),
    file: {
      read: path => hostCall('read', path, ''),
      write: (path, content) => hostCall('write', path, content)
    },
    http: (url, options = {}) => hostCall('http', url, JSON.stringify(options)),
    shell: command => hostCall('shell', command, '')
  })

  globalThis.onecha = globalThis.oneach // Existing plugins use the original global.

  return async (name, command, args) => {
    if (!name) return JSON.stringify(definitions)
    const fn = command ? commands.get(command) : tools.get(name)
    if (!fn) throw new Error('Unknown plugin handler: ' + name)
    const result = await fn(JSON.parse(args))
    return typeof result === 'string' ? result : JSON.stringify(result ?? null)
  }
})()
