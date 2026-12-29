/**
 * The one place the schema library comes in.
 *
 * It is the slim build of zod: the same checks, written as functions
 * (`z.optional(x)`, not `x.optional()`), so a page loads only the ones it
 * uses. That took 15 KB off the first load, a tenth of it. The slim build has
 * no words for a failed check until a language is set, and the
 * pages quote those words when an answer has an unexpected shape.
 */
import * as z from 'zod/mini'
import en from 'zod/v4/locales/en.js'

z.config(en())

export { z }
