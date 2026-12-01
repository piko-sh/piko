import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function orderCreate(input) {
  return createActionBuilder("order.Create", input);
}
export function reportFetch() {
  return createActionBuilder("report.Fetch", {});
}
export const action = {
  order: {
    Create: orderCreate
  },
  report: {
    Fetch: reportFetch
  }
};
registerActionFunction("order.Create", orderCreate);
registerActionFunction("report.Fetch", reportFetch);
