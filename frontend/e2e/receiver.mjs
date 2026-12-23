// Records the requests that workflows send. GET /received returns them.
import { createServer } from 'node:http'

const received = []
createServer(async (req, res) => {
  let body = ''
  for await (const chunk of req) body += chunk
  res.setHeader('Content-Type', 'application/json')
  if (req.url === '/received') return res.end(JSON.stringify(received))
  const key = req.headers['x-api-key']
  received.push({ method: req.method, url: req.url, body, key })
  res.end(JSON.stringify({ delivered: true, key })) // repeats the secret, which history must hide
}).listen(80)
