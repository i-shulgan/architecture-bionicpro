// CRA 5 / TypeScript 4.9 uses legacy module resolution, which cannot read the
// adapter's package.exports.types. Runtime imports still use the public entrypoint.
declare module 'keycloak-js' {
  export { default } from 'keycloak-js/lib/keycloak';
  export * from 'keycloak-js/lib/keycloak';
}
