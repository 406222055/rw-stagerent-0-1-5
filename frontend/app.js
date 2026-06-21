const state = {
  inventory: [],
  orders: [],
  dashboard: {},
  pendingOrder: null,
};

const statusText = {
  reserved: "待出库",
  outbound: "已出库",
  returned: "待结算",
  settled: "已结算",
  canceled: "已取消",
};

const money = new Intl.NumberFormat("zh-CN", { style: "currency", currency: "CNY" });

document.addEventListener("DOMContentLoaded", () => {
  const start = new Date();
  const end = new Date();
  end.setDate(end.getDate() + 2);
  const startInput = document.querySelector("[name=startDate]");
  const endInput = document.querySelector("[name=endDate]");
  if (startInput) startInput.valueAsDate = start;
  if (endInput) endInput.valueAsDate = end;
  const refreshBtn = document.getElementById("refreshBtn");
  if (refreshBtn) refreshBtn.addEventListener("click", loadOverview);
  const statusFilter = document.getElementById("statusFilter");
  if (statusFilter) statusFilter.addEventListener("change", renderOrders);
  const orderForm = document.getElementById("orderForm");
  if (orderForm) orderForm.addEventListener("submit", createOrder);
  const cancelBtn = document.getElementById("cancelConflictBtn");
  if (cancelBtn) cancelBtn.addEventListener("click", hideConflictModal);
  const confirmBtn = document.getElementById("confirmConflictBtn");
  if (confirmBtn) confirmBtn.addEventListener("click", submitWithConflictConfirmed);
  loadOverview();
});

async function loadOverview() {
  const data = await request("/api/overview");
  state.inventory = data.inventory;
  state.orders = data.orders;
  state.dashboard = data.dashboard;
  renderMetrics();
  renderInventoryPicker();
  renderOrders();
}

function renderMetrics() {
  const metrics = [
    ["进行中订单", state.dashboard.activeOrders || 0],
    ["待结算订单", state.dashboard.toSettle || 0],
    ["应收金额", money.format(state.dashboard.monthlyDue || 0)],
    ["占用押金", money.format(state.dashboard.depositHeld || 0)],
  ];
  document.getElementById("metrics").innerHTML = metrics.map(([label, value]) => `
    <article class="metric"><span>${label}</span><strong>${value}</strong></article>
  `).join("");
}

function renderInventoryPicker() {
  document.getElementById("inventoryPicker").innerHTML = state.inventory.map(item => `
    <div class="equip-row">
      <div>
        <strong>${item.name}</strong>
        <small>可用 ${item.available}/${item.stock}，日租 ${money.format(item.dailyRate)}</small>
      </div>
      <input type="number" min="0" max="${item.available}" value="0" data-equipment="${item.id}" aria-label="${item.name} 数量">
    </div>
  `).join("");
}

function renderOrders() {
  const filter = document.getElementById("statusFilter").value;
  const orders = filter ? state.orders.filter(order => order.status === filter) : state.orders;
  document.getElementById("orders").innerHTML = orders.map(order => {
    const items = order.lines.map(line => {
      const equipment = state.inventory.find(item => item.id === line.equipmentId);
      return `<li>${equipment ? equipment.name : line.equipmentId} × ${line.quantity}</li>`;
    }).join("");
    const events = order.events.slice(-4).reverse().map(event => `<li>${event.action}：${event.note}</li>`).join("");
    return `
      <article class="order">
        <div class="order-head">
          <div>
            <h3>${order.id} · ${order.clientName}</h3>
            <p>${order.eventName}｜${order.startDate} 至 ${order.endDate}</p>
          </div>
          <span class="status">${statusText[order.status] || order.status}</span>
        </div>
        <div class="summary">
          <div><span>应收</span><strong>${money.format(order.payableAmount)}</strong></div>
          <div><span>押金</span><strong>${money.format(order.deposit)}</strong></div>
          <div><span>损耗</span><strong>${money.format(order.damageFee)}</strong></div>
          <div><span>退还</span><strong>${money.format(order.refundAmount)}</strong></div>
        </div>
        <ul class="items">${items}</ul>
        <ul class="events">${events}</ul>
        <div class="actions">${renderActions(order)}</div>
      </article>
    `;
  }).join("") || `<p>没有符合条件的订单。</p>`;
}

function renderActions(order) {
  const actions = [];
  if (order.status === "reserved") {
    actions.push(`<button class="secondary" onclick="outbound('${order.id}')">确认出库</button>`);
    actions.push(`<button class="danger" onclick="cancelOrder('${order.id}')">取消订单</button>`);
  }
  if (order.status === "outbound") {
    actions.push(`<button class="secondary" onclick="returnOrder('${order.id}')">登记归还</button>`);
    actions.push(`<button class="danger" onclick="cancelOrder('${order.id}')">取消并回滚库存</button>`);
  }
  if (order.status === "returned") {
    actions.push(`<button class="primary" onclick="settleOrder('${order.id}')">完成结算</button>`);
  }
  return actions.join("");
}

async function createOrder(event) {
  event.preventDefault();
  const form = new FormData(event.currentTarget);
  const lines = [...document.querySelectorAll("[data-equipment]")]
    .map(input => ({ equipmentId: input.dataset.equipment, quantity: Number(input.value) }))
    .filter(line => line.quantity > 0);

  const orderData = {
    clientName: form.get("clientName"),
    eventName: form.get("eventName"),
    startDate: form.get("startDate"),
    endDate: form.get("endDate"),
    deposit: Number(form.get("deposit")),
    transportFee: Number(form.get("transportFee")),
    setupFee: Number(form.get("setupFee")),
    discount: Number(form.get("discount")),
    lines,
  };

  state.pendingOrder = { form: event.currentTarget, data: orderData };

  try {
    const conflictResult = await request("/api/orders/check-conflicts", {
      method: "POST",
      body: JSON.stringify({
        startDate: orderData.startDate,
        endDate: orderData.endDate,
        lines: orderData.lines,
      }),
    });

    if (conflictResult.hasConflicts) {
      showConflictModal(conflictResult.conflicts);
    } else {
      await submitOrder(orderData, false);
      event.currentTarget.reset();
      loadOverview();
    }
  } catch (err) {
    if (err.status === 409 && err.conflicts) {
      if (!state.pendingOrder || !state.pendingOrder.form) {
        state.pendingOrder = { form: event.currentTarget, data: orderData };
      }
      showConflictModal(err.conflicts);
    }
  }
}

function showConflictModal(conflicts) {
  const listHtml = conflicts.map(conflict => {
    const ordersHtml = conflict.conflictOrders.map(order =>
      `<li>${order.orderId}｜${order.startDate} 至 ${order.endDate}</li>`
    ).join("");
    return `
      <div class="conflict-item">
        <strong>${conflict.equipmentName}</strong>
        <small>设备编号：${conflict.equipmentId}</small>
        <small>冲突数量：${conflict.conflictingQty} 台</small>
        <ul class="conflict-orders">${ordersHtml}</ul>
      </div>
    `;
  }).join("");
  document.getElementById("conflictList").innerHTML = listHtml;
  document.getElementById("conflictModal").hidden = false;
}

function hideConflictModal() {
  document.getElementById("conflictModal").hidden = true;
  state.pendingOrder = null;
}

async function submitWithConflictConfirmed() {
  if (!state.pendingOrder) return;
  document.getElementById("conflictModal").hidden = true;
  try {
    await submitOrder(state.pendingOrder.data, true);
    state.pendingOrder.form.reset();
    state.pendingOrder = null;
    loadOverview();
  } catch (err) {
    if (err.status === 409 && err.conflicts) {
      showConflictModal(err.conflicts);
    }
  }
}

async function submitOrder(orderData, conflictConfirmed) {
  try {
    await request("/api/orders", {
      method: "POST",
      body: JSON.stringify({
        ...orderData,
        conflictConfirmed,
      }),
    });
    if (conflictConfirmed) {
      toast("订单已创建，已记录设备时段冲突确认。");
    } else {
      toast("订单已创建，刷新后仍会保留。");
    }
  } catch (err) {
    if (err.status === 409 && err.conflicts) {
      if (!state.pendingOrder || !state.pendingOrder.data) {
        state.pendingOrder = { data: orderData };
      }
      showConflictModal(err.conflicts);
    }
    throw err;
  }
}

async function outbound(id) {
  await request(`/api/orders/${id}/outbound`, { method: "POST" });
  toast("已出库，库存已扣减。");
  loadOverview();
}

async function returnOrder(id) {
  const order = state.orders.find(item => item.id === id);
  const damaged = [];
  for (const line of order.lines) {
    const equipment = state.inventory.find(item => item.id === line.equipmentId);
    const value = prompt(`${equipment ? equipment.name : line.equipmentId} 损坏数量，订单数量 ${line.quantity}`, "0");
    const quantity = Number(value || 0);
    if (quantity > 0) damaged.push({ equipmentId: line.equipmentId, quantity });
  }
  const actualReturn = prompt("实际归还日期，晚于结束日期会产生逾期费", new Date().toISOString().slice(0, 10));
  await request(`/api/orders/${id}/return`, {
    method: "POST",
    body: JSON.stringify({ damagedItems: damaged, actualReturn, note: "前端登记归还" }),
  });
  toast("归还已登记，库存已恢复并重算损耗/逾期。");
  loadOverview();
}

async function settleOrder(id) {
  const note = prompt("结算备注", "财务确认应收和押金退还");
  await request(`/api/orders/${id}/settle`, { method: "POST", body: JSON.stringify({ note }) });
  toast("订单已结算。");
  loadOverview();
}

async function cancelOrder(id) {
  const fee = Number(prompt("取消费，不能超过押金", "300") || 0);
  const reason = prompt("取消原因", "客户调整活动计划");
  await request(`/api/orders/${id}/cancel`, { method: "POST", body: JSON.stringify({ fee, reason }) });
  toast("订单已取消，已出库订单会恢复库存。");
  loadOverview();
}

async function request(url, options = {}) {
  const response = await fetch(url, {
    headers: { "Content-Type": "application/json" },
    ...options,
  });
  const data = await response.json();
  if (!response.ok) {
    if (response.status === 409 && data.conflicts) {
      const err = new Error(data.error || "存在设备时段冲突");
      err.conflicts = data.conflicts;
      err.status = 409;
      throw err;
    }
    toast(data.error || "请求失败");
    throw new Error(data.error || "request failed");
  }
  return data;
}

function toast(message) {
  const box = document.getElementById("toast");
  box.textContent = message;
  box.hidden = false;
  clearTimeout(window.toastTimer);
  window.toastTimer = setTimeout(() => {
    box.hidden = true;
  }, 2600);
}
