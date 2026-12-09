import { Suspense } from "react";
import { LoginForm } from "@/components/forms";

export default function Page() {
  return (
    <Suspense>
      <LoginForm />
    </Suspense>
  );
}
