export function childEnv() {
  const env = { ...process.env };
  delete env.BATON_JWT_SECRET;
  delete env.BATON_DATABASE_URL;
  return env;
}
