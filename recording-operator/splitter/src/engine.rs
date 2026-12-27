//! The model, on OpenVINO and the processor.
//!
//! OpenVINO reads the ONNX file as it is. No test covers this module,
//! because the tests load no model.

use std::path::Path;

use openvino::{
    CompiledModel, Core, DeviceType, ElementType, InferRequest, RwPropertyKey, Shape, Tensor,
};

use crate::model::Model;
use crate::work::Splitter;

pub struct Engine {
    request: InferRequest,
    input: Tensor,
    // The request needs the compiled model, and that needs the core.
    _compiled: CompiledModel,
    _core: Core,
}

impl Engine {
    /// Loads the weights of a model. `threads` is how many threads a step
    /// uses. They inherit the priority of the thread that calls this.
    pub fn load(model: &Model, directory: &Path, threads: usize) -> Result<Self, String> {
        let path = model.weights(directory);
        let failure = |error: String| format!("loading {}: {error}", path.display());
        Self::open(model, &path, threads).map_err(|error| failure(error.to_string()))
    }

    fn open(
        model: &Model,
        path: &Path,
        threads: usize,
    ) -> Result<Self, Box<dyn std::error::Error>> {
        // OpenVINO's error for a missing file doesn't say that it's missing.
        std::fs::File::open(path)?;
        let mut core = Core::new()?;
        let threads = threads.to_string();
        core.set_properties(
            &DeviceType::CPU,
            [
                (RwPropertyKey::HintPerformanceMode, "LATENCY"),
                (RwPropertyKey::InferenceNumThreads, threads.as_str()),
            ],
        )?;
        let network = core.read_model_from_file(&path.to_string_lossy(), "")?;
        let compiled = core.compile_model(&network, DeviceType::CPU)?;
        let mut request = compiled.create_infer_request()?;
        let window = model.window as i64;
        let input = Tensor::new(ElementType::F32, &Shape::new(&[1, 2, window])?)?;
        request.set_input_tensor(&input)?;
        let output = request.get_output_tensor()?;
        let (got, want) = (
            output.get_shape()?.get_dimensions().to_vec(),
            [1, model.parts.len() as i64, 2, window],
        );
        if got != want {
            return Err(format!("the output has the shape {got:?}, want {want:?}").into());
        }
        Ok(Self {
            request,
            input,
            _compiled: compiled,
            _core: core,
        })
    }

    fn infer(&mut self, mix: &[f32], parts: &mut [f32]) -> Result<(), openvino::InferenceError> {
        self.input.get_data_mut::<f32>()?.copy_from_slice(mix);
        self.request.infer()?;
        parts.copy_from_slice(self.request.get_output_tensor()?.get_data::<f32>()?);
        Ok(())
    }
}

impl Splitter for Engine {
    fn split(&mut self, mix: &[f32], parts: &mut [f32]) -> Result<(), String> {
        self.infer(mix, parts)
            .map_err(|error| format!("splitting the song: {error}"))
    }
}
