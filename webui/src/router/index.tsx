import { lazy } from "react";
import { Routes, Route, Outlet } from "react-router-dom";
import Layout from "@/components/layouts/main-layout";
import Home from "@/pages/home";
import Login from "@/pages/login";
import { ProtectedRoute } from "@/components/protected-route";
import { LazyBoundary } from "@/components/common/lazy-boundary";

const Settings = lazy(() => import("@/pages/settings"));
const Logs = lazy(() => import("@/pages/logs"));
const MCPConsent = lazy(() => import("@/pages/mcp-consent"));
const Magnet = lazy(() => import("@/pages/magnet"));
const Discovery = lazy(() => import("@/pages/discovery"));

export default function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<Login />} />
      <Route
        path="/mcp-consent"
        element={
          <ProtectedRoute>
            <LazyBoundary>
              <MCPConsent />
            </LazyBoundary>
          </ProtectedRoute>
        }
      />
      <Route
        element={
          <ProtectedRoute>
            <Layout>
              <LazyBoundary>
                <Outlet />
              </LazyBoundary>
            </Layout>
          </ProtectedRoute>
        }
      >
        <Route path="/" element={<Home />} />
        <Route path="/discover" element={<Discovery />} />
        <Route path="/settings" element={<Settings />} />
        <Route path="/logs" element={<Logs />} />
        <Route path="/download" element={<Magnet />} />
        {/* 其他路由 */}
      </Route>
      {/* 404页面 */}
      <Route path="*" element={<div>404 Not Found</div>} />
    </Routes>
  );
}
