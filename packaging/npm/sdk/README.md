# @flutics/sdk

TypeScript types for the [Flutics](https://github.com/flutics/flutics) app SDK. The Flutics server provides the code when your app runs. This package has no working code: importing it outside Flutics throws an error.

Optional install for editors, `tsc`, and agents:

```bash
npm i -D @flutics/sdk
```

Use the same version as your Flutics server release when you pin it.

If your project has `src/flutics-env.d.ts` from `flutics init`, that ambient module declaration takes precedence over these types. Remove `src/flutics-env.d.ts` when you want the package types instead.
