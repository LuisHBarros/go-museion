import { QueryClientProvider } from "@tanstack/react-query";
import { createRoot } from "react-dom/client";
import { RouterProvider } from "react-router/dom";
import { SessionDialog } from "./Auth";
import { queryClient } from "./api/client";
import { router } from "./routes";
import "./styles/app.css";
import "./global.css";

const root = document.getElementById("root");
if (root)
  createRoot(root).render(
    <QueryClientProvider client={queryClient}>
      <SessionDialog />
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
