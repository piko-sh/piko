import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function actionsPing() {
  return createActionBuilder("actions.Ping", {});
}
export const action = {
  actions: {
    Ping: actionsPing
  }
};
registerActionFunction("actions.Ping", actionsPing);
