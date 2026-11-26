import { AuthGuard, RootRedirect } from "@baton/views";

export default function Home() {
  return <AuthGuard><RootRedirect /></AuthGuard>;
}
