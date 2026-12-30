// gui/e2e leaves ".ts" out of its imports, which Node does not. This lets both work together.
import { registerHooks } from 'node:module';

registerHooks({
  resolve: (name, context, next) => next(context.parentURL?.includes('/gui/e2e/') && /^\.\.?\/[^.]+$/.test(name) ? `${name}.ts` : name, context),
});
