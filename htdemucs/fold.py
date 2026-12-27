"""Fold the constants of an ONNX model, and write the result.

The published htdemucs_6s has more than 11,000 Constant nodes, and some
runtimes take minutes to load it. ONNX Runtime's basic level computes
each node whose inputs are constant and removes redundant nodes. It
changes no weight, and it fuses no operators of its own, so another
runtime can still load the result.

Usage: fold.py <model> <result>
"""

import sys

import onnxruntime as ort

options = ort.SessionOptions()
options.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_BASIC
options.optimized_model_filepath = sys.argv[2]
# One thread, so the sums of a folded constant have one order.
options.intra_op_num_threads = 1
options.inter_op_num_threads = 1
ort.InferenceSession(sys.argv[1], options, providers=["CPUExecutionProvider"])
