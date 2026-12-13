import { defineConfig } from 'fumadocs-mdx/config'

import { remarkSamples } from './lib/remark-samples'
import { remarkSignatures } from './lib/remark-signatures'

export default defineConfig({
  mdxOptions: { remarkPlugins: [remarkSamples, remarkSignatures] },
})
