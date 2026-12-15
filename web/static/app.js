(function () {
  "use strict";

  var toastEl = document.getElementById("toast");
  var toastTimer = null;

  function toast(message) {
    if (!toastEl) return;
    toastEl.textContent = message;
    toastEl.classList.add("is-visible");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      toastEl.classList.remove("is-visible");
    }, 2200);
  }

  function fallbackCopy(text) {
    var area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    area.style.pointerEvents = "none";
    document.body.appendChild(area);
    area.select();
    var ok = false;
    try {
      ok = document.execCommand("copy");
    } catch (err) {
      ok = false;
    }
    document.body.removeChild(area);
    return ok;
  }

  function copyText(text) {
    if (!text) return Promise.resolve(false);
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).then(
        function () { return true; },
        function () { return fallbackCopy(text); }
      );
    }
    return Promise.resolve(fallbackCopy(text));
  }

  function resolveCopyText(el) {
    if (el.hasAttribute("data-copy-value")) {
      return el.getAttribute("data-copy-value") || "";
    }
    var selector = el.getAttribute("data-copy-target");
    if (!selector) return "";
    var target = document.querySelector(selector);
    return target ? (target.textContent || "").trim() : "";
  }

  document.addEventListener("click", function (event) {
    var copyBtn = event.target.closest("[data-copy-value], [data-copy-target]");
    if (copyBtn) {
      event.preventDefault();
      copyText(resolveCopyText(copyBtn)).then(function (ok) {
        toast(ok ? "已复制到剪贴板" : "复制失败，请手动选择");
      });
      return;
    }

    var projectBtn = event.target.closest("[data-delete-project]");
    if (projectBtn) {
      event.preventDefault();
      deleteProject(projectBtn.getAttribute("data-delete-project"));
      return;
    }

    var fileBtn = event.target.closest("[data-delete-file]");
    if (fileBtn) {
      event.preventDefault();
      deleteFile(fileBtn.getAttribute("data-project"), fileBtn.getAttribute("data-file"));
      return;
    }

    var privacyBtn = event.target.closest("[data-toggle-private]");
    if (privacyBtn) {
      event.preventDefault();
      toggleProjectPrivacy(privacyBtn.getAttribute("data-toggle-private"), privacyBtn.getAttribute("data-private") !== "true");
    }
  });

  function redirectToLogin() {
    var next = window.location.pathname + window.location.search + window.location.hash;
    window.location.href = "/login?next=" + encodeURIComponent(next);
  }

  function deleteRequest(url) {
    return fetch(url, {
      method: "DELETE",
      credentials: "same-origin"
    }).then(function (response) {
      if (response.status === 401 || response.status === 403) {
        redirectToLogin();
        return false;
      }
      if (!response.ok) {
        return response.json().catch(function () { return {}; }).then(function (data) {
          window.alert(data.error || ("删除失败：" + response.status));
          return false;
        });
      }
      return true;
    }).catch(function () {
      window.alert("网络错误，请稍后重试。");
      return false;
    });
  }

  function deleteProject(slug) {
    if (!slug || !window.confirm("确定删除项目 “" + slug + "” 及其中所有文件？此操作不可恢复。")) return;
    deleteRequest("/api/projects/" + encodeURIComponent(slug)).then(function (ok) {
      if (ok) window.location.href = "/";
    });
  }

  function deleteFile(project, file) {
    if (!project || !file) return;
    if (!window.confirm("确定删除 “" + file + ".html”？此操作不可恢复。")) return;
    var url = "/api/projects/" + encodeURIComponent(project) + "/files/" + encodeURIComponent(file);
    deleteRequest(url).then(function (ok) {
      if (ok) window.location.reload();
    });
  }

  function toggleProjectPrivacy(slug, makePrivate) {
    if (!slug) return;
    var message = makePrivate
      ? "确定将项目设为私有？私有项目的预览链接必须登录控制台或使用带签名的链接访问。"
      : "确定将项目设为公开？项目内所有文件将可通过预览链接公开访问。";
    if (!window.confirm(message)) return;
    fetch("/api/projects/" + encodeURIComponent(slug), {
      method: "PATCH",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ "private": makePrivate })
    }).then(function (response) {
      if (response.status === 401 || response.status === 403) {
        redirectToLogin();
        return;
      }
      if (!response.ok) {
        return response.json().catch(function () { return {}; }).then(function (data) {
          window.alert(data.error || ("操作失败：" + response.status));
        });
      }
      window.location.reload();
    }).catch(function () {
      window.alert("网络错误，请稍后重试。");
    });
  }

  // Manual refresh for the console project list.
  document.querySelectorAll("[data-refresh]").forEach(function (button) {
    button.addEventListener("click", function () {
      window.location.reload();
    });
  });

  // Simple client-side filtering for project cards.
  document.querySelectorAll("[data-filter-projects]").forEach(function (input) {
    input.addEventListener("input", function () {
      var query = input.value.trim().toLowerCase();
      var cards = document.querySelectorAll("[data-search]");
      var visible = 0;
      cards.forEach(function (card) {
        var haystack = (card.getAttribute("data-search") || "").toLowerCase();
        var match = !query || haystack.indexOf(query) !== -1;
        card.hidden = !match;
        if (match) visible += 1;
      });
      var empty = document.getElementById("emptySearch");
      if (empty) empty.hidden = visible > 0 || cards.length === 0;
    });
  });

  // Simple client-side filtering for files inside a project.
  document.querySelectorAll("[data-filter-files]").forEach(function (input) {
    input.addEventListener("input", function () {
      var query = input.value.trim().toLowerCase();
      document.querySelectorAll(".file-item").forEach(function (item) {
        var haystack = ((item.getAttribute("data-title") || "") + " " + (item.getAttribute("data-name") || "")).toLowerCase();
        item.hidden = query !== "" && haystack.indexOf(query) === -1;
      });
    });
  });

  // Switch files inside the project workspace without a page reload.
  var frame = document.getElementById("previewFrame");
  if (frame) {
    var titleEl = document.getElementById("previewTitle");
    var pathEl = document.getElementById("previewFile");
    var openLink = document.getElementById("openPreview");
    var copyBtn = document.querySelector("[data-copy-preview]");
    var deleteBtn = document.getElementById("deleteFileBtn");

    var refreshPreview = document.querySelector("[data-refresh-preview]");
    if (refreshPreview) {
      refreshPreview.addEventListener("click", function () {
        try {
          frame.contentWindow.location.reload();
        } catch (err) {
          frame.src = frame.src;
        }
        toast("已刷新预览");
      });
    }

    document.querySelectorAll("[data-preview-file]").forEach(function (link) {
      link.addEventListener("click", function (event) {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();

        document.querySelectorAll("[data-preview-file]").forEach(function (item) {
          item.classList.remove("is-active");
        });
        link.classList.add("is-active");

        var href = link.getAttribute("href");
        var title = link.getAttribute("data-title") || "";
        var path = link.getAttribute("data-path") || "";
        var url = link.getAttribute("data-url") || "";
        var bareUrl = link.getAttribute("data-bare-url") || (path + "?bare=1");

        frame.src = href;
        if (titleEl) titleEl.textContent = title;
        if (pathEl) pathEl.textContent = path;
        if (openLink) openLink.setAttribute("href", bareUrl);
        if (copyBtn) copyBtn.setAttribute("data-copy-value", url);
        if (deleteBtn) deleteBtn.setAttribute("data-file", link.getAttribute("data-name") || "");
        document.title = title ? title + " · html-preview" : "html-preview";

        var pageUrl = link.getAttribute("data-page-url");
        if (pageUrl && window.history.replaceState) {
          window.history.replaceState(null, "", pageUrl);
        }
      });
    });
  }
})();
