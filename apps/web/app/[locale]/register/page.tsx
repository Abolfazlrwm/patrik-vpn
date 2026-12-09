import { Suspense } from "react";
import { RegisterForm } from "@/components/forms";

export default function Page() {
  return (
    <Suspense>
      <RegisterForm />
    </Suspense>
  );
}
