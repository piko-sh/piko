import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function contextRead(key) {
  return createActionBuilder("context.Read", { key });
}
export function logWrite(input) {
  return createActionBuilder("log.Write", input);
}
export function multipartSend(attachment) {
  return createActionBuilder("multipart.Send", { attachment });
}
export function pikobinderBind(input) {
  return createActionBuilder("pikobinder.Bind", input);
}
export function reflectScan(input) {
  return createActionBuilder("reflect.Scan", input);
}
export const action = {
  context: {
    Read: contextRead
  },
  log: {
    Write: logWrite
  },
  multipart: {
    Send: multipartSend
  },
  pikobinder: {
    Bind: pikobinderBind
  },
  reflect: {
    Scan: reflectScan
  }
};
registerActionFunction("context.Read", contextRead);
registerActionFunction("log.Write", logWrite);
registerActionFunction("multipart.Send", multipartSend);
registerActionFunction("pikobinder.Bind", pikobinderBind);
registerActionFunction("reflect.Scan", reflectScan);
