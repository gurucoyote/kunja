(function () {
  "use strict";

  function closeMenu(item) {
    var menu = item.querySelector(".row-menu");
    var row = item.querySelector(".task-row");
    if (!menu || !row) return;
    menu.hidden = true;
    row.setAttribute("aria-expanded", "false");
  }

  function openMenu(item) {
    var menu = item.querySelector(".row-menu");
    var row = item.querySelector(".task-row");
    if (!menu || !row) return;
    var open = document.querySelectorAll(".task .row-menu:not([hidden])");
    open.forEach(function (m) {
      var li = m.closest(".task");
      if (li && li !== item) closeMenu(li);
    });
    menu.hidden = false;
    row.setAttribute("aria-expanded", "true");
    var first = menu.querySelector("button, a");
    if (first) first.focus();
  }

  var rows = document.querySelectorAll(".task-row");
  rows.forEach(function (row) {
    var item = row.closest(".task");
    row.setAttribute("aria-expanded", "false");
    row.setAttribute("aria-haspopup", "true");
    row.addEventListener("click", function (event) {
      event.preventDefault();
      var menu = item.querySelector(".row-menu");
      if (menu && menu.hidden) {
        openMenu(item);
      } else {
        closeMenu(item);
        row.focus();
      }
    });
    row.addEventListener("dblclick", function () {
      var detail = row.getAttribute("data-detail");
      if (detail) window.location.href = detail;
    });
    item.addEventListener("keydown", function (event) {
      if (event.key === "Escape") {
        var menu = item.querySelector(".row-menu");
        if (menu && !menu.hidden) {
          closeMenu(item);
          row.focus();
        }
      }
    });
  });

  document.addEventListener("click", function (event) {
    if (event.target.closest(".task")) return;
    document.querySelectorAll(".task .row-menu:not([hidden])").forEach(function (m) {
      var li = m.closest(".task");
      if (li) closeMenu(li);
    });
  });

  if ("serviceWorker" in navigator) {
    var baseMeta = document.querySelector('meta[name="base-path"]');
    var basePath = baseMeta ? (baseMeta.getAttribute("content") || "/") : "/";
    if (basePath.slice(-1) !== "/") basePath += "/";
    var hadController = !!navigator.serviceWorker.controller;
    navigator.serviceWorker.addEventListener("controllerchange", function () {
      if (hadController) window.location.reload();
    });
    window.addEventListener("load", function () {
      navigator.serviceWorker.register(basePath + "sw.js", { scope: basePath }).then(function (reg) {
        if (reg.update) reg.update().catch(function () {});
      }).catch(function () {});
    });
  }
})();
