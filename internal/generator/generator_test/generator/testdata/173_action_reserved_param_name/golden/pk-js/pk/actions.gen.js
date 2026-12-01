import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function echoRun(in_) {
  return createActionBuilder("echo.Run", in_);
}
export const action = {
  echo: {
    Run: echoRun
  }
};
registerActionFunction("echo.Run", echoRun);
