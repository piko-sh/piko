(function() {
    var REFRESH_INTERVAL_MS = 90000;
    var DEFAULT_ACTION = "submit";
    var INPUT_SELECTOR = "input[data-captcha-provider=recaptcha_v3]";

    if (window.__pikoCaptchaRecaptcha) {
        return;
    }

    function sanitiseAction(name) {
        return String(name).replace(/[^A-Za-z0-9/_]/gu, "_");
    }

    function tokenFor(input, action) {
        return new Promise(function(resolve, reject) {
            try {
                grecaptcha.ready(function() {
                    try {
                        Promise.resolve(grecaptcha.execute(input.dataset.captchaSitekey, {
                            action: sanitiseAction(action)
                        })).then(function(token) {
                            input.value = token;
                            resolve(token);
                        }, reject);
                    } catch (error) {
                        reject(error);
                    }
                });
            } catch (error) {
                reject(error);
            }
        });
    }

    function pageLoadAction(input) {
        return input.dataset.captchaAction || DEFAULT_ACTION;
    }

    function refreshRecaptchaTokens() {
        document.querySelectorAll(INPUT_SELECTOR + "[data-captcha-initialized]").forEach(function(input) {
            tokenFor(input, pageLoadAction(input)).catch(function() {});
        });
    }

    function initRecaptchas() {
        document.querySelectorAll(INPUT_SELECTOR + ":not([data-captcha-initialized])").forEach(function(input) {
            input.setAttribute("data-captcha-initialized", "true");
            tokenFor(input, pageLoadAction(input)).catch(function() {});
        });
    }

    function refreshForAction(currentToken, actionName) {
        var inputs = document.querySelectorAll(INPUT_SELECTOR);
        for (var i = 0; i < inputs.length; i++) {
            var input = inputs[i];
            if (input.value === currentToken) {
                if (typeof grecaptcha === "undefined") {
                    return Promise.resolve(null);
                }
                return tokenFor(input, input.dataset.captchaAction || actionName);
            }
        }
        return Promise.resolve(null);
    }

    function onWidgetInit() {
        if (typeof grecaptcha !== "undefined") {
            initRecaptchas();
        }
    }

    var refreshTimer = setInterval(function() {
        if (typeof grecaptcha !== "undefined") {
            refreshRecaptchaTokens();
        }
    }, REFRESH_INTERVAL_MS);

    window.__pikoCaptchaRefreshers = window.__pikoCaptchaRefreshers || [];
    window.__pikoCaptchaRefreshers.push(refreshForAction);
    document.addEventListener("piko:widgetinit", onWidgetInit);

    window.__pikoCaptchaRecaptcha = {
        stop: function() {
            clearInterval(refreshTimer);
            document.removeEventListener("piko:widgetinit", onWidgetInit);
            var refreshers = window.__pikoCaptchaRefreshers || [];
            var index = refreshers.indexOf(refreshForAction);
            if (index !== -1) {
                refreshers.splice(index, 1);
            }
            if (window.__pikoCaptchaRecaptchaReady === initRecaptchas) {
                delete window.__pikoCaptchaRecaptchaReady;
            }
            delete window.__pikoCaptchaRecaptcha;
        }
    };

    if (typeof grecaptcha !== "undefined") {
        initRecaptchas();
    } else {
        window.__pikoCaptchaRecaptchaReady = initRecaptchas;
    }
})();
