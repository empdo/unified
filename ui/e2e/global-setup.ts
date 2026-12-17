import { spawn, spawnSync, type ChildProcess } from 'node:child_process'
import { copyFileSync, createWriteStream, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { OWNER_PASSWORD } from './accounts'
import { API_KEY, startFakeJellyfin } from './fake-jellyfin'

/**
 * Builds unified from this tree and starts it, offline and harmless, on a
 * scratch config:
 *
 *  - temp data, download, movies and tv folders, nothing from config/;
 *  - no indexers, no TMDB key, no other API keys;
 *  - torrent traffic bound to loopback (vpn_interface = "lo");
 *  - its own web port and torrent port, both free;
 *  - a fake Jellyfin (fake-jellyfin.ts) to sign members in against;
 *  - a movie and a show in the library (testdata/e2e/seed).
 *
 * The ports come from playwright.config.ts through the environment.
 * Everything is stopped, and the scratch folder removed, afterwards.
 * E2E_KEEP=1 keeps the folder; E2E_SKIP_BUILD=1 reuses ui/dist.
 */
export default async function globalSetup() {
  const ui = resolve(dirname(fileURLToPath(import.meta.url)), '..')
  const root = resolve(ui, '..')
  const webPort = Number(process.env.E2E_WEB_PORT)
  const torrentPort = Number(process.env.E2E_TORRENT_PORT)
  if (!webPort || !torrentPort || webPort === torrentPort) throw new Error('E2E_WEB_PORT and E2E_TORRENT_PORT must be two different ports')

  const run = (cmd: string, args: string[], cwd: string, env?: NodeJS.ProcessEnv) => {
    const r = spawnSync(cmd, args, { cwd, env: env ?? process.env, stdio: 'inherit' })
    if (r.status !== 0) throw new Error(`${cmd} ${args.join(' ')} failed (${r.status ?? r.signal})`)
  }

  // The binary embeds ui/dist, so the UI under test is built first.
  if (!process.env.E2E_SKIP_BUILD) run('pnpm', ['run', 'build'], ui)

  const dir = mkdtempSync(join(tmpdir(), 'unified-e2e-'))
  const bin = join(dir, 'unified')
  const seed = join(dir, 'seed')
  run('go', ['build', '-o', bin, '.'], root)
  run('go', ['build', '-o', seed, './testdata/e2e/seed'], root)

  const jellyfin = await startFakeJellyfin()
  const toml = (s: string) => JSON.stringify(s)
  const folders = ['data', 'download', 'movies', 'tv', 'home']
  folders.forEach((f) => mkdirSync(join(dir, f)))
  const config = join(dir, 'config.toml')
  writeFileSync(
    config,
    [
      `data_dir = ${toml(join(dir, 'data'))}`,
      `download_dir = ${toml(join(dir, 'download'))}`,
      `movies_dir = ${toml(join(dir, 'movies'))}`,
      `tv_dir = ${toml(join(dir, 'tv'))}`,
      `listen_port = ${torrentPort}`,
      `vpn_interface = "lo"`,
      `backup_keep = 0`,
      // Free space on the machine running the tests must not decide what the pages say.
      `min_free_gb = 0`,
      `jellyfin_url = ${toml(jellyfin.url)}`,
      `jellyfin_api_key = ${toml(API_KEY)}`,
      '',
    ].join('\n'),
  )

  // Nothing of the developer's own environment (UNIFIED_PASSWORD, UNIFIED_CONFIG, ...) leaks in.
  const env: NodeJS.ProcessEnv = Object.fromEntries(Object.entries(process.env).filter(([k]) => !k.startsWith('UNIFIED_')))
  Object.assign(env, { UNIFIED_CONFIG: config, HOME: join(dir, 'home'), XDG_CONFIG_HOME: join(dir, 'home', '.config') })

  run(seed, ['-password', OWNER_PASSWORD, '-jellyfin'], root, env)

  const log = createWriteStream(join(dir, 'unified.log'))
  const server: ChildProcess = spawn(bin, ['serve', '--addr', `127.0.0.1:${webPort}`], { cwd: dir, env, stdio: ['ignore', 'pipe', 'pipe'] })
  server.stdout?.pipe(log)
  server.stderr?.pipe(log)
  let exited = false
  server.once('exit', () => (exited = true))

  const base = `http://127.0.0.1:${webPort}`
  for (let i = 0; ; i++) {
    if (exited) throw new Error(`unified exited while starting; see ${join(dir, 'unified.log')}`)
    try {
      // The sign-in page answers without a session, once the server is up.
      if ((await fetch(`${base}/api/v1/unified/signin`)).ok) break
    } catch {
      // not listening yet
    }
    if (i > 150) throw new Error(`unified did not start; see ${join(dir, 'unified.log')}`)
    await new Promise((r) => setTimeout(r, 100))
  }

  return async function globalTeardown() {
    if (!exited) {
      server.kill('SIGTERM')
      await new Promise<void>((resolve) => {
        const t = setTimeout(() => (server.kill('SIGKILL'), resolve()), 10_000)
        server.once('exit', () => (clearTimeout(t), resolve()))
      })
    }
    await jellyfin.close()
    log.end()
    // The server's log is the first thing to read when a test fails.
    mkdirSync(join(ui, 'test-results'), { recursive: true })
    if (existsSync(join(dir, 'unified.log'))) copyFileSync(join(dir, 'unified.log'), join(ui, 'test-results', 'unified-server.log'))
    if (jellyfin.unknown.length) console.warn(`The fake Jellyfin did not know: ${[...new Set(jellyfin.unknown)].join(', ')}`)
    if (process.env.E2E_KEEP) console.log(`Scratch folder kept: ${dir}`)
    else rmSync(dir, { recursive: true, force: true })
  }
}
