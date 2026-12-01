import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function brokenBadSignature() {
  return createActionBuilder("broken.BadSignature", {});
}
export const action = {
  broken: {
    BadSignature: brokenBadSignature
  }
};
registerActionFunction("broken.BadSignature", brokenBadSignature);
