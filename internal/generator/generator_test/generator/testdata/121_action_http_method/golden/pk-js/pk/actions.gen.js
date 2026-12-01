import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function resourceFetch(input) {
  return createActionBuilder("resource.Fetch", input).setMethod("GET");
}
export const action = {
  resource: {
    Fetch: resourceFetch
  }
};
registerActionFunction("resource.Fetch", resourceFetch);
