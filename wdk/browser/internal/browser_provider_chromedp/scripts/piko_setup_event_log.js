(async () => {
    window.eventLog = [];
    const { bus } = await import('/_piko/dist/ppframework.core.es.js');
    if (!bus.__pikoEventLogInstalled) {
        const copyDetail = (detail) => {
            if (detail === undefined) return null;
            try {
                return structuredClone(detail);
            } catch {
                try {
                    return JSON.parse(JSON.stringify(detail));
                } catch {
                    return detail;
                }
            }
        };
        const originalEmit = bus.emit;
        bus.emit = function (eventName, detail) {
            if (Array.isArray(window.eventLog)) {
                window.eventLog.push({ event: eventName, detail: copyDetail(detail), timestamp: Date.now() });
            }
            return originalEmit.call(this, eventName, detail);
        };
        bus.__pikoEventLogInstalled = true;
    }
})()
