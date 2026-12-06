import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function reportFetch(input) {
  return createActionBuilder("report.Fetch", input);
}
export const action = {
  report: {
    Fetch: reportFetch
  }
};
registerActionFunction("report.Fetch", reportFetch);
