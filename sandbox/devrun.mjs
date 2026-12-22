// club runs this from sandbox/dev.go: node devrun.mjs <srt package> <policy.json> -- argv...
// Exit 125 with a "club-srt: " line means srt can't sandbox here.
import { spawn } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'

const fail = msg => {
  process.stderr.write('club-srt: ' + msg + '\n')
  process.exit(125)
}

const [pkg, policyFile, sep, ...argv] = process.argv.slice(2)
if (!pkg || !policyFile || sep !== '--' || argv.length === 0) fail('usage: devrun.mjs <srt package> <policy.json> -- command...')

let SandboxManager
try {
  ;({ SandboxManager } = await import(pathToFileURL(join(pkg, 'dist', 'index.js')).href))
} catch (e) {
  fail('cannot load srt: ' + e.message)
}

const deps = SandboxManager.checkDependencies()
const missing = (deps.errors ?? []).filter(e => !/^socat\b/.test(e))
if (missing.length > 0) fail(missing.join('; '))

let policy
try {
  policy = JSON.parse(readFileSync(policyFile, 'utf8'))
} catch (e) {
  fail('cannot read the policy: ' + e.message)
}

const quote = a => "'" + a.replace(/'/g, `'\\''`) + "'"
const project = process.cwd()
try {
  process.chdir(pkg)
} catch (e) {
  fail(e.message)
}
const command = 'cd ' + quote(project) + ' && exec ' + argv.map(quote).join(' ')
let wrapped
try {
  const machLookup = policy.network?.allowMachLookup ?? []
  SandboxManager.updateConfig({
    network: { allowAllUnixSockets: true, ...(machLookup.length > 0 && { allowMachLookup: machLookup }) },
    filesystem: policy.filesystem,
  })
  wrapped = await SandboxManager.wrapWithSandbox(command, undefined, { filesystem: policy.filesystem })
} catch (e) {
  fail(e.message)
}
if (wrapped === command) fail('srt returned the command without a sandbox')
if (process.platform === 'linux' && /--unshare-net\b/.test(wrapped)) fail('this srt would cut the network off')
if (process.platform === 'darwin' && !/\(allow network\\?\*\)/.test(wrapped)) fail('this srt would cut the network off')
if (process.env.CLUB_SRT_PRINT === '1') {
  process.stdout.write(wrapped + '\n')
  process.exit(0)
}

const child = spawn('/bin/sh', ['-c', 'exec ' + wrapped], { stdio: 'inherit' })
for (const s of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(s, () => child.kill(s))
child.on('error', e => fail(e.message))
child.on('exit', (code, signal) => {
  SandboxManager.cleanupAfterCommand()
  if (signal) {
    process.exitCode = 128 + ({ SIGHUP: 1, SIGINT: 2, SIGKILL: 9, SIGTERM: 15 }[signal] ?? 1)
  } else {
    process.exitCode = code ?? 0
  }
})
