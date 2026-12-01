import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function zzaBC() {
  return createActionBuilder("zza.BC", {});
}
export function zzaBC2() {
  return createActionBuilder("zzaB.C", {});
}
export const action = {
  zza: {
    BC: zzaBC
  },
  zzaB: {
    C: zzaBC2
  }
};
registerActionFunction("zza.BC", zzaBC);
registerActionFunction("zzaB.C", zzaBC2);
