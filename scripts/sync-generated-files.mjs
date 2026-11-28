import { readFileSync, writeFileSync } from 'node:fs'
import { spawnSync } from 'node:child_process'
import { join } from 'node:path'

function canonicalContents(output) {
  if (!output.path.endsWith('.go')) return output.contents

  const formatted = spawnSync('gofmt', [], {
    input: output.contents,
    encoding: 'utf8',
  })
  if (formatted.error) {
    throw new Error(`Failed to run gofmt for ${output.path}: ${formatted.error.message}`, { cause: formatted.error })
  }
  if (formatted.status !== 0) {
    throw new Error(`Failed to format ${output.path}: ${formatted.stderr}`)
  }
  return formatted.stdout
}

export function syncGeneratedFiles(root, outputs) {
  const canonicalOutputs = outputs.map(output => ({
    ...output,
    contents: canonicalContents(output),
  }))

  if (!process.argv.includes('--check')) {
    for (const output of canonicalOutputs) {
      writeFileSync(join(root, output.path), output.contents)
    }
    return
  }

  const staleFiles = []
  for (const output of canonicalOutputs) {
    const outputPath = join(root, output.path)
    try {
      if (readFileSync(outputPath, 'utf8') !== output.contents) {
        staleFiles.push(output.path)
      }
    } catch (error) {
      if (error.code !== 'ENOENT') throw error
      staleFiles.push(output.path)
    }
  }

  if (staleFiles.length > 0) {
    console.error(`Generated files are out of date:\n${staleFiles.map(path => `  - ${path}`).join('\n')}`)
    console.error('Run the generator without --check to update them.')
    process.exitCode = 1
    return
  }

  console.log(`Generated files are up to date (${canonicalOutputs.length}).`)
}
