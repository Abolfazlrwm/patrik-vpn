import { Suspense } from "react";
import { ForgotForm } from "@/components/forms";

export default function Page() {
  return (
    <Suspense>
      <ForgotForm />
    </Suspense>
  );
}
