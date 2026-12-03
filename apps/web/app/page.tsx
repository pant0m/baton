import { AuthGuard } from "@baton/views/shared/auth-guard";
import { RootRedirect } from "@baton/views/layout/root-redirect";

export default function Home() {
  return <AuthGuard><RootRedirect /></AuthGuard>;
}
